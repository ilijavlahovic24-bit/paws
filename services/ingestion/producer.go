package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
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

// franz-go uses idempotentn producer and acks=all by default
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
	received := p.now().UTC()
	records := make([]*kgo.Record, 0, len(events))
	for _, e := range events {
		val, err := json.Marshal(TenantUsageEvent{TenantID: tenantID, Event: e, ReceivedAt: received})
		if err != nil {
			return err
		}
		records = append(records, &kgo.Record{Key: []byte(tenantID), Value: val})
	}
	return p.client.ProduceSync(ctx, records...).FirstErr()
}

func (p *kafkaPublisher) close() {
	p.client.Close()
}
