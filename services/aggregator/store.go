package main

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Event is a single usage event as the aggregator sees it after decoding.
type Event struct {
	TenantID   string
	EventID    string
	Meter      string
	Quantity   int64
	EventTime  time.Time
	ReceivedAt time.Time
	Properties map[string]string
}

type applyResult struct {
	Inserted   int // new events (written and aggregated)
	Duplicates int // already seen, skipped
	Late       int // new events that arrived later than allowed
}

type store struct {
	// pool must connect as the non-owner application role, otherwise RLS is bypassed.
	pool            *pgxpool.Pool
	allowedLateness time.Duration
}

type aggKey struct {
	tenantID string
	meter    string
	bucket   time.Time
}

type aggVal struct {
	quantity int64
	count    int64
}

// applyBatch groups events by tenant and writes each tenant in its own transaction.
// If one tenant succeeds and a later one fails, the caller retries the whole batch;
// the already written events are then skipped as duplicates, so retries are safe.
func (s *store) applyBatch(ctx context.Context, evs []Event) (applyResult, error) {
	var total applyResult

	byTenant := make(map[string][]Event)
	var order []string // keeps tenant processing order deterministic
	for _, e := range evs {
		if _, ok := byTenant[e.TenantID]; !ok {
			order = append(order, e.TenantID)
		}
		byTenant[e.TenantID] = append(byTenant[e.TenantID], e)
	}

	for _, t := range order {
		r, err := s.applyTenant(ctx, t, byTenant[t])
		if err != nil {
			return total, err
		}
		total.Inserted += r.Inserted
		total.Duplicates += r.Duplicates
		total.Late += r.Late
	}
	return total, nil
}

// applyTenant writes the events of ONE tenant in a single transaction:
// raw events (with deduplication), late events and hourly aggregates.
// If anything fails nothing is written, so the batch can be safely retried.
func (s *store) applyTenant(ctx context.Context, tenantID string, evs []Event) (applyResult, error) {
	var res applyResult
	if len(evs) == 0 {
		return res, nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx) // harmless after a successful Commit

	// Tenant context for Row-Level Security. The third argument (is_local = true)
	// scopes the setting to this transaction, so it cannot leak to other users of
	// the same pooled connection.
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID); err != nil {
		return res, err
	}

	// 1) Raw events. RETURNING 1 yields a row only if the insert really happened;
	// for a duplicate there is no row (pgx.ErrNoRows).
	lateFlags := make([]bool, len(evs))
	insert := &pgx.Batch{}
	for i, e := range evs {
		lateFlags[i] = isLate(e.EventTime, e.ReceivedAt, s.allowedLateness)
		props := []byte("{}")
		if e.Properties != nil {
			if props, err = json.Marshal(e.Properties); err != nil {
				return res, err
			}
		}
		insert.Queue(
			`INSERT INTO usage.events
			   (tenant_id, event_id, meter, quantity, event_time, received_at, late, properties)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
			 ON CONFLICT (tenant_id, event_id) DO NOTHING
			 RETURNING 1`,
			e.TenantID, e.EventID, e.Meter, e.Quantity, e.EventTime, e.ReceivedAt, lateFlags[i], string(props))
	}

	br := tx.SendBatch(ctx, insert)
	var fresh []int // indexes of events that were actually inserted
	for i := range evs {
		var one int
		err := br.QueryRow().Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			res.Duplicates++
			continue
		}
		if err != nil {
			br.Close()
			return res, err
		}
		fresh = append(fresh, i)
	}
	if err := br.Close(); err != nil {
		return res, err
	}
	res.Inserted = len(fresh)

	// 2) Aggregate only the NEW events in memory and record the late ones.
	aggs := make(map[aggKey]aggVal)
	lateBatch := &pgx.Batch{}
	for _, i := range fresh {
		e := evs[i]
		k := aggKey{e.TenantID, e.Meter, bucketStart(e.EventTime)}
		v := aggs[k]
		v.quantity += e.Quantity
		v.count++
		aggs[k] = v

		if lateFlags[i] {
			res.Late++
			lateBatch.Queue(
				`INSERT INTO usage.late_events
				   (tenant_id, event_id, meter, quantity, event_time, received_at)
				 VALUES ($1, $2, $3, $4, $5, $6)
				 ON CONFLICT (tenant_id, event_id) DO NOTHING`,
				e.TenantID, e.EventID, e.Meter, e.Quantity, e.EventTime, e.ReceivedAt)
		}
	}
	if err := execAll(ctx, tx, lateBatch); err != nil {
		return res, err
	}

	// 3) Upsert the aggregates. Keys are sorted so that two concurrent transactions
	// always lock rows in the same order (prevents deadlocks).
	keys := make([]aggKey, 0, len(aggs))
	for k := range aggs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.tenantID != b.tenantID {
			return a.tenantID < b.tenantID
		}
		if a.meter != b.meter {
			return a.meter < b.meter
		}
		return a.bucket.Before(b.bucket)
	})

	aggBatch := &pgx.Batch{}
	for _, k := range keys {
		v := aggs[k]
		aggBatch.Queue(
			`INSERT INTO usage.aggregates (tenant_id, meter, bucket_start, quantity, event_count)
			 VALUES ($1, $2, $3, $4, $5)
			 ON CONFLICT (tenant_id, meter, bucket_start) DO UPDATE
			 SET quantity    = usage.aggregates.quantity    + EXCLUDED.quantity,
			     event_count = usage.aggregates.event_count + EXCLUDED.event_count`,
			k.tenantID, k.meter, k.bucket, v.quantity, v.count)
	}
	if err := execAll(ctx, tx, aggBatch); err != nil {
		return res, err
	}

	if err := tx.Commit(ctx); err != nil {
		return res, err
	}
	return res, nil
}

// execAll sends all statements in one network round trip and checks each result.
func execAll(ctx context.Context, tx pgx.Tx, b *pgx.Batch) error {
	if b.Len() == 0 {
		return nil
	}
	br := tx.SendBatch(ctx, b)
	for i := 0; i < b.Len(); i++ {
		if _, err := br.Exec(); err != nil {
			br.Close()
			return err
		}
	}
	return br.Close()
}
