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
	Inserted   int // novi događaji (upisani i agregirani)
	Duplicates int // već viđeni, preskočeni
	Late       int // novi događaji koji su kasnili
}

type store struct {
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

// applyBatch upisuje ceo batch u JEDNOJ transakciji:
// sirovi događaji (sa deduplikacijom), kasni događaji i satni agregati.
// Ako bilo šta pukne, ništa se ne upisuje, pa se batch bezbedno ponavlja.
func (s *store) applyBatch(ctx context.Context, evs []Event) (applyResult, error) {
	var res applyResult
	if len(evs) == 0 {
		return res, nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx) // posle uspešnog Commit-a je bezopasan

	// 1) Sirovi događaji. RETURNING 1 vrati red samo ako je upis zaista izvršen;
	// ako je događaj duplikat, nema reda (pgx.ErrNoRows).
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
	var fresh []int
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

	// 2) Agregiramo u memoriji samo NOVE događaje; beležimo kasne.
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

	// 3) Upsert agregata. Ključeve sortiramo da dve paralelne transakcije
	// uvek zaključavaju redove istim redosledom (sprečava deadlock).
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

// execAll šalje sve naredbe u jednom mrežnom putovanju i proverava svaku.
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
