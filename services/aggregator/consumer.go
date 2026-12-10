package main

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

const usageTopic = "usage.events.v1"

// wireEvent corresponds to the TenantUsageEvent wrapper that writes the ingestion.
type wireEvent struct {
	TenantID string `json:"tenant_id"`
	Event    struct {
		EventID    string            `json:"event_id"`
		Meter      string            `json:"meter"`
		Quantity   int64             `json:"quantity"`
		EventTime  time.Time         `json:"event_time"`
		Properties map[string]string `json:"properties"`
	} `json:"event"`
	ReceivedAt time.Time `json:"received_at"`
}

// decode returns false for a message that can never succeed (bad JSON or invalid fields).
// Such a message would otherwise block the batch forever (CHECK quantity > 0 would fail every time).
func decode(r *kgo.Record) (Event, bool) {
	var w wireEvent
	if err := json.Unmarshal(r.Value, &w); err != nil {
		return Event{}, false
	}
	e := w.Event
	if w.TenantID == "" || e.EventID == "" || e.Meter == "" || e.Quantity <= 0 ||
		e.EventTime.IsZero() || w.ReceivedAt.IsZero() {
		return Event{}, false
	}
	return Event{
		TenantID:   w.TenantID,
		EventID:    e.EventID,
		Meter:      e.Meter,
		Quantity:   e.Quantity,
		EventTime:  e.EventTime,
		ReceivedAt: w.ReceivedAt,
		Properties: e.Properties,
	}, true
}

type consumer struct {
	client *kgo.Client
	store  *store
}

func newConsumer(brokers []string, group string, st *store) (*consumer, error) {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(usageTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), // new group reads from beginning
		kgo.DisableAutoCommit(),                           // offset we confirm ourselves, after DB commit
		kgo.BlockRebalanceOnPoll(),                        // no rebalancing during batch processing
	)
	if err != nil {
		return nil, err
	}
	return &consumer{client: cl, store: st}, nil
}

func (c *consumer) close() { c.client.Close() }

// run runs until the context is cancelled.
// The order is crucial: 1) write to database, 2) then commit offset.
// The gap between 1) and 2) means the batch will be reprocessed, which is safe
// because applyBatch is idempotent (at-least-once + deduplication = effectively exactly once).
func (c *consumer) run(ctx context.Context) {
	for {
		fetches := c.client.PollRecords(ctx, 500)
		if ctx.Err() != nil || fetches.IsClientClosed() {
			return
		}
		fetches.EachError(func(topic string, part int32, err error) {
			log.Printf("fetch %s/%d: %v", topic, part, err)
		})

		recs := fetches.Records()
		if len(recs) > 0 {
			evs := make([]Event, 0, len(recs))
			skipped := 0
			for _, r := range recs {
				if e, ok := decode(r); ok {
					evs = append(evs, e)
				} else {
					skipped++
					log.Printf("skipping invalid message %s/%d/%d", r.Topic, r.Partition, r.Offset)
				}
			}

			res, ok := c.applyWithRetry(ctx, evs)
			if !ok { // ctx cancelled during retries: don't commit anything
				c.client.AllowRebalance()
				return
			}
			if err := c.client.CommitRecords(ctx, recs...); err != nil {
				log.Printf("commit offset: %v (batch will be retried, deduplication will neutralize it)", err)
			}
			log.Printf("batch: poruka=%d novih=%d duplikata=%d kasnih=%d preskočeno=%d",
				len(recs), res.Inserted, res.Duplicates, res.Late, skipped)
		}
		c.client.AllowRebalance()
	}
}

// applyWithRetry retries the same batch with an exponential backoff until the database accepts it.
// The offset is not committed, so nothing is lost or skipped.
func (c *consumer) applyWithRetry(ctx context.Context, evs []Event) (applyResult, bool) {
	backoff := 500 * time.Millisecond
	for {
		res, err := c.store.applyBatch(ctx, evs)
		if err == nil {
			return res, true
		}
		log.Printf("writing batch failed: %v (retrying in %s)", err, backoff)
		select {
		case <-ctx.Done():
			return res, false
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}
