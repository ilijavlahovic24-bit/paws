package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"

	"github.com/joho/godotenv"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	godotenv.Load("../../.env")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	adminKey := os.Getenv("ADMIN_KEY")
	if adminKey == "" {
		log.Fatal("ADMIN_KEY nije postavljen")
	}
	brokers := strings.Split(envOr("KAFKA_BROKERS", "localhost:9092"), ",")
	verifyURL := envOr("CONTROL_PLANE_URL", "http://localhost:8091") + "/internal/verify"

	pub, err := newKafkaPublisher(brokers)
	if err != nil {
		log.Fatalf("kafka: %v", err)
	}
	defer pub.close()

	a := &api{
		auth:    newAuthenticator(verifyURL, adminKey),
		limiter: newRateLimiter(1000, 5000),
		val:     newValidator(),
		pub:     pub,
	}

	srv := &http.Server{Addr: ":" + envOr("INGESTION_PORT", "8092"), Handler: a.routes()}
	go func() {
		<-ctx.Done()
		srv.Shutdown(context.Background())
	}()

	log.Printf("ingestion sluša na %s", srv.Addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
