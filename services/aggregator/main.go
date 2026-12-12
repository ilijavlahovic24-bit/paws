package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"google.golang.org/grpc"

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

func main() {
	godotenv.Load("../../.env") // error ignored on purpose: if the file is missing, the real environment is used

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// Owner connection: used only to run migrations (DDL, roles, RLS policies).
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL not set")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatalf("pgx pool: %v", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		log.Fatalf("ping: %v", err)
	}
	if err := migrate(ctx, pool); err != nil {
		log.Fatalf("migrations: %v", err)
	}

	// Application connection: a non-owner role, so Row-Level Security applies.
	appDSN := os.Getenv("APP_DATABASE_URL")
	if appDSN == "" {
		log.Fatal("APP_DATABASE_URL not set")
	}
	appPool, err := pgxpool.New(ctx, appDSN)
	if err != nil {
		log.Fatalf("app pool: %v", err)
	}
	defer appPool.Close()
	if err := appPool.Ping(ctx); err != nil {
		log.Fatalf("app ping: %v", err)
	}

	st := &store{pool: appPool, allowedLateness: defaultAllowedLateness}

	// gRPC query API (UsageQueryService).
	lis, err := net.Listen("tcp", ":"+envOr("AGGREGATOR_GRPC_PORT", "9091"))
	if err != nil {
		log.Fatalf("grpc listen: %v", err)
	}
	gs := grpc.NewServer()
	pb.RegisterUsageQueryServiceServer(gs, &queryServer{store: st})
	go func() {
		if err := gs.Serve(lis); err != nil {
			log.Printf("grpc serve: %v", err)
		}
	}()
	defer gs.GracefulStop()
	log.Println("aggregator gRPC listening on " + lis.Addr().String())

	// Kafka consumer (blocks until ctx is cancelled).
	brokers := strings.Split(envOr("KAFKA_BROKERS", "localhost:9092"), ",")
	c, err := newConsumer(brokers, "aggregator", st)
	if err != nil {
		log.Fatalf("kafka: %v", err)
	}
	defer c.close()

	log.Println("aggregator consuming topic " + usageTopic)
	c.run(ctx)
	log.Println("aggregator stopped")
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
