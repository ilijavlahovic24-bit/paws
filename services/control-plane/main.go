package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	telemetry "github.com/ilijavlahovic24-bit/paws/libs/otel"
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
	shutdownTelemetry, err := telemetry.Init(context.Background(), "control-plane")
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

	// Owner connection: migrations, the control schema and cross-tenant admin reads.
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL not set")
	}
	adminKey := os.Getenv("ADMIN_KEY")
	if adminKey == "" {
		return errors.New("ADMIN_KEY not set")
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

	// Application connection: non-owner role, so Row-Level Security applies to billing data.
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

	uc, err := newGRPCUsageClient(envOr("AGGREGATOR_GRPC_ADDR", "localhost:9091"))
	if err != nil {
		return fmt.Errorf("usage client: %w", err)
	}
	defer uc.close()
	ic, err := newGRPCInvoicingClient(envOr("INVOICING_GRPC_ADDR", "localhost:9092"))
	if err != nil {
		return fmt.Errorf("invoicing client: %w", err)
	}
	defer ic.close()

	bs := &billingStore{app: appPool, owner: pool}
	origins, err := parseOrigins(envOr("CORS_ALLOWED_ORIGINS", "http://localhost:5173"))
	if err != nil {
		return err
	}
	handler := corsMiddleware(origins, (&server{
		pool:     pool,
		adminKey: adminKey,
		env:      "live",
		bs:       bs,
		runner:   &billingRunner{store: bs, usage: uc},
		usage:    uc,
		pdf:      ic,
	}).routes())

	srv := &http.Server{
		Addr:    ":" + envOr("CONTROL_PLANE_PORT", "8091"),
		Handler: telemetry.HTTPHandler(handler, "control-plane"),
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		drainCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(drainCtx); err != nil {
			slog.Warn("shutdown failed", "error", err)
		}
	}()

	slog.Info("control-plane listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done // wait for in-flight requests before closing pools and clients
	return nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.control_migrations (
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
			`SELECT EXISTS (SELECT 1 FROM public.control_migrations WHERE name = $1)`,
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
			`INSERT INTO public.control_migrations (name) VALUES ($1)`, e.Name()); err != nil {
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
