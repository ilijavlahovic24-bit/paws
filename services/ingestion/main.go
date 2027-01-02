package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	telemetry "github.com/ilijavlahovic24-bit/paws/libs/otel"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	// .env must be loaded before telemetry reads OTEL_EXPORTER_OTLP_ENDPOINT
	godotenv.Load("../../.env")

	// Logger with trace_id support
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
	shutdownTelemetry, err := telemetry.Init(context.Background(), "ingestion")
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

	adminKey := os.Getenv("ADMIN_KEY")
	if adminKey == "" {
		return errors.New("ADMIN_KEY nije postavljen")
	}
	brokers := strings.Split(envOr("KAFKA_BROKERS", "localhost:9092"), ",")
	verifyURL := envOr("CONTROL_PLANE_URL", "http://localhost:8091") + "/internal/verify"

	pub, err := newKafkaPublisher(brokers)
	if err != nil {
		return fmt.Errorf("kafka: %w", err)
	}
	defer pub.close()

	a := &api{
		auth:    newAuthenticator(verifyURL, adminKey),
		limiter: newRateLimiter(1000, 5000),
		val:     newValidator(),
		pub:     pub,
	}

	srv := &http.Server{
		Addr:    ":" + envOr("INGESTION_PORT", "8092"),
		Handler: telemetry.HTTPHandler(a.routes(), "ingestion"),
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

	slog.Info("ingestion sluša", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done // wait for in-flight requests before closing the publisher
	return nil
}
