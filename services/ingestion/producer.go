package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	telemetry "github.com/ilijavlahovic24-bit/paws/libs/otel"
)

const usageTopic = "usage.events.v1"

type TenantUsageEvent struct {
	TenantID   string     `json:"tenant_id"`
	Event      UsageEvent `json:"event"`
	ReceivedAt time.Time  `json:"received_at"`
}

type publisher interface {
	publish(ctx context.Context, tenantID string, events []UsageEvent) error
	close()
}

type kafkaPublisher struct {
	client *kgo.Client
	now    func() time.Time
}

// franz-go uses an idempotent producer and acks=all by default
func newKafkaPublisher(brokers []string) (*kafkaPublisher, error) {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.DefaultProduceTopic(usageTopic),
		kgo.ProducerLinger(5*time.Millisecond),
	)
	if err != nil {
		return nil, err
	}
	return &kafkaPublisher{client: cl, now: time.Now}, nil
}

// publish writes the entire batch; the message key is tenant_id (same tenant, same partition).
func (p *kafkaPublisher) publish(ctx context.Context, tenantID string, events []UsageEvent) error {
	// One producer span for the whole batch
	ctx, span := otel.Tracer("ingestion").Start(ctx, "publish "+usageTopic,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", usageTopic),
			attribute.Int("messaging.batch.message_count", len(events)),
		))
	defer span.End()

	// Trace context travels to the consumer in record headers
	var headers []kgo.RecordHeader
	for k, v := range telemetry.Inject(ctx) {
		headers = append(headers, kgo.RecordHeader{Key: k, Value: []byte(v)})
	}

	received := p.now().UTC()
	records := make([]*kgo.Record, 0, len(events))
	for _, e := range events {
		val, err := json.Marshal(TenantUsageEvent{TenantID: tenantID, Event: e, ReceivedAt: received})
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "marshal failed")
			return err
		}
		records = append(records, &kgo.Record{Key: []byte(tenantID), Value: val, Headers: headers})
	}

	if err := p.client.ProduceSync(ctx, records...).FirstErr(); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "produce failed")
		return err
	}
	return nil
}

func (p *kafkaPublisher) close() {
	p.client.Close()
}
