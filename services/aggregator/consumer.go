package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	telemetry "github.com/ilijavlahovic24-bit/paws/libs/otel"
)

const usageTopic = "usage.events.v1"

// Time from produce to database write. Prometheus: paws_aggregator_delay_seconds
var processingDelay, _ = otel.Meter("aggregator").Float64Histogram("paws.aggregator.delay",
	metric.WithUnit("s"),
	metric.WithExplicitBucketBoundaries(0.1, 0.5, 1, 5, 10, 30, 60, 300))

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

// remoteContext restores the producer's trace context from record headers.
func remoteContext(base context.Context, r *kgo.Record) context.Context {
	h := make(map[string]string, len(r.Headers))
	for _, x := range r.Headers {
		h[x.Key] = string(x.Value)
	}
	return telemetry.Extract(base, h)
}

// startBatchSpan continues the trace of the first record and links the other traces.
func startBatchSpan(ctx context.Context, recs []*kgo.Record) (context.Context, trace.Span) {
	parent := remoteContext(ctx, recs[0])
	seen := map[trace.TraceID]bool{trace.SpanContextFromContext(parent).TraceID(): true}

	var links []trace.Link
	for _, r := range recs[1:] {
		sc := trace.SpanContextFromContext(remoteContext(context.Background(), r))
		if sc.IsValid() && !seen[sc.TraceID()] {
			seen[sc.TraceID()] = true
			links = append(links, trace.Link{SpanContext: sc})
		}
	}

	return otel.Tracer("aggregator").Start(parent, "process "+usageTopic,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithLinks(links...),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", usageTopic),
			attribute.Int("messaging.batch.message_count", len(recs)),
		))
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
			slog.Error("fetch failed", "topic", topic, "partition", part, "error", err)
		})

		if recs := fetches.Records(); len(recs) > 0 {
			if !c.processBatch(ctx, recs) {
				c.client.AllowRebalance()
				return
			}
		}
		c.client.AllowRebalance()
	}
}

// processBatch returns false if the context was cancelled during retries.
func (c *consumer) processBatch(ctx context.Context, recs []*kgo.Record) bool {
	ctx, span := startBatchSpan(ctx, recs)
	defer span.End()

	evs := make([]Event, 0, len(recs))
	skipped := 0
	for _, r := range recs {
		if e, ok := decode(r); ok {
			evs = append(evs, e)
		} else {
			skipped++
			slog.WarnContext(ctx, "skipping invalid message",
				"topic", r.Topic, "partition", r.Partition, "offset", r.Offset)
		}
	}

	res, ok := c.applyWithRetry(ctx, evs)
	if !ok { // don't commit anything
		return false
	}
	for _, r := range recs {
		processingDelay.Record(ctx, time.Since(r.Timestamp).Seconds())
	}
	if err := c.client.CommitRecords(ctx, recs...); err != nil {
		slog.ErrorContext(ctx, "commit offset failed, batch will be retried", "error", err)
	}
	slog.InfoContext(ctx, "batch processed", "messages", len(recs), "new", res.Inserted,
		"duplicates", res.Duplicates, "late", res.Late, "skipped", skipped)
	return true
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
		span := trace.SpanFromContext(ctx)
		span.RecordError(err)
		slog.ErrorContext(ctx, "writing batch failed", "error", err, "retry_in", backoff.String())
		select {
		case <-ctx.Done():
			span.SetStatus(codes.Error, "batch not written")
			return res, false
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}
