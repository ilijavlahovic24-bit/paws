package main

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestKafkaPublish(t *testing.T) {
	brokers := os.Getenv("KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("KAFKA_BROKERS nije postavljen")
	}
	p, err := newKafkaPublisher([]string{brokers})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ev := UsageEvent{EventID: "smoke-1", Meter: "api_calls", Quantity: 1, EventTime: time.Now()}
	if err := p.publish(ctx, "ten_smoke", []UsageEvent{ev}); err != nil {
		t.Fatal(err)
	}
}
