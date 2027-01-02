package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"

	telemetry "github.com/ilijavlahovic24-bit/paws/libs/otel"
	pb "github.com/ilijavlahovic24-bit/paws/libs/pb/paws/v1"
)

//go:embed migrations/*.up.sql
var migrationsFS embed.FS

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// newPool creates a pgx pool that records a span for every query.
func newPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.Tracer = otelpgx.NewTracer()
	return pgxpool.NewWithConfig(ctx, cfg)
}

func main() {
	godotenv.Load("../../.env") // error ignored on purpose: if the file is missing, the real environment is used

	slog.SetDefault(slog.New(telemetry.NewLogHandler(slog.NewJSONHandler(os.Stdout, nil))))

	// log.Fatal only here, so that all defers inside run() execute first
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Registered first, so it runs last and flushes everything
	shutdownTelemetry, err := telemetry.Init(context.Background(), "aggregator")
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTelemetry(flushCtx); err != nil {
			slog.Warn("telemetry flush failed", "error", err)
		}
	}()

	// Owner connection: used only to run migrations (DDL, roles, RLS policies).
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL not set")
	}
	pool, err := newPool(ctx, dsn)
	if err != nil {
		return fmt.Errorf("pgx pool: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}

	// Application connection: a non-owner role, so Row-Level Security applies.
	appDSN := os.Getenv("APP_DATABASE_URL")
	if appDSN == "" {
		return errors.New("APP_DATABASE_URL not set")
	}
	appPool, err := newPool(ctx, appDSN)
	if err != nil {
		return fmt.Errorf("app pool: %w", err)
	}
	defer appPool.Close()
	if err := appPool.Ping(ctx); err != nil {
		return fmt.Errorf("app ping: %w", err)
	}

	st := &store{pool: appPool, allowedLateness: defaultAllowedLateness}

	// gRPC query API (UsageQueryService).
	lis, err := net.Listen("tcp", ":"+envOr("AGGREGATOR_GRPC_PORT", "9091"))
	if err != nil {
		return fmt.Errorf("grpc listen: %w", err)
	}
	gs := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	pb.RegisterUsageQueryServiceServer(gs, &queryServer{store: st})
	go func() {
		if err := gs.Serve(lis); err != nil {
			slog.Error("grpc serve", "error", err)
		}
	}()
	defer gs.GracefulStop()
	slog.Info("aggregator gRPC listening", "addr", lis.Addr().String())

	// Kafka consumer (blocks until ctx is cancelled).
	brokers := strings.Split(envOr("KAFKA_BROKERS", "localhost:9092"), ",")
	c, err := newConsumer(brokers, "aggregator", st)
	if err != nil {
		return fmt.Errorf("kafka: %w", err)
	}
	defer c.close()

	slog.Info("aggregator consuming", "topic", usageTopic)
	c.run(ctx)
	slog.Info("aggregator stopped")
	return nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.usage_migrations (
		name       TEXT PRIMARY KEY,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`)
	if err != nil {
		return err
	}

	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, e := range entries {
		var done bool
		err := pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM public.usage_migrations WHERE name = $1)`,
			e.Name()).Scan(&done)
		if err != nil {
			return err
		}
		if done {
			continue
		}

		sql, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("%s: %w", e.Name(), err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO public.usage_migrations (name) VALUES ($1)`, e.Name()); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		log.Printf("applied migration %s", e.Name())
	}
	return nil
}
