package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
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

	// Owner connection: migrations, the control schema and cross-tenant admin reads.
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL not set")
	}
	adminKey := os.Getenv("ADMIN_KEY")
	if adminKey == "" {
		log.Fatal("ADMIN_KEY not set")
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

	// Application connection: non-owner role, so Row-Level Security applies to billing data.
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

	uc, err := newGRPCUsageClient(envOr("AGGREGATOR_GRPC_ADDR", "localhost:9091"))
	if err != nil {
		log.Fatalf("usage client: %v", err)
	}
	defer uc.close()
	ic, err := newGRPCInvoicingClient(envOr("INVOICING_GRPC_ADDR", "localhost:9092"))
	if err != nil {
		log.Fatalf("invoicing client: %v", err)
	}
	defer ic.close()
	bs := &billingStore{app: appPool, owner: pool}
	origins, err := parseOrigins(envOr("CORS_ALLOWED_ORIGINS", "http://localhost:5173"))
	if err != nil {
		log.Fatal(err)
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

	srv := &http.Server{Addr: ":" + envOr("CONTROL_PLANE_PORT", "8091"), Handler: handler}
	go func() {
		<-ctx.Done()
		srv.Shutdown(context.Background())
	}()

	log.Printf("control-plane listening on %s", srv.Addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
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
