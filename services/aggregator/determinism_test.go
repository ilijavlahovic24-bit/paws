package main

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
	"time"
)

// bucketKey identifies an aggregate row independent of the tenant.
// The bucket is kept as Unix seconds so keys compare reliably (no time zone pointers).
type bucketKey struct {
	meter string
	unix  int64
}

// genEvents builds a reproducible set of unique events (fixed seed).
// Event times span 72h, so a good part of them counts as late.
func genEvents(n int) []Event {
	rng := rand.New(rand.NewSource(42))
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	meters := []string{"api_calls", "storage_gb", "compute_seconds"}
	evs := make([]Event, n)
	for i := range evs {
		age := time.Duration(rng.Intn(72*60))*time.Minute + time.Duration(rng.Intn(60))*time.Second
		evs[i] = Event{
			EventID:    fmt.Sprintf("ev-%d", i),
			Meter:      meters[rng.Intn(len(meters))],
			Quantity:   int64(1 + rng.Intn(10)),
			EventTime:  now.Add(-age),
			ReceivedAt: now,
		}
	}
	return evs
}

func withTenant(evs []Event, tenant string) []Event {
	out := make([]Event, len(evs))
	for i, e := range evs {
		e.TenantID = tenant
		out[i] = e
	}
	return out
}

// expected is the "oracle": the correct answer computed in plain Go,
// independent of the database and of the order events arrive in.
func expected(evs []Event, lateness time.Duration) (aggs map[bucketKey]aggVal, late int) {
	aggs = make(map[bucketKey]aggVal)
	for _, e := range evs {
		k := bucketKey{e.Meter, bucketStart(e.EventTime).Unix()}
		v := aggs[k]
		v.quantity += e.Quantity
		v.count++
		aggs[k] = v
		if isLate(e.EventTime, e.ReceivedAt, lateness) {
			late++
		}
	}
	return aggs, late
}

// readState reads what actually ended up in the database for a tenant
// (through the owner pool, so no tenant context is required).
func readState(t *testing.T, tenant string) (aggs map[bucketKey]aggVal, events, late int) {
	t.Helper()
	ctx := context.Background()
	aggs = make(map[bucketKey]aggVal)

	rows, err := ownerPool.Query(ctx,
		`SELECT meter, bucket_start, quantity, event_count FROM usage.aggregates WHERE tenant_id = $1`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var meter string
		var bucket time.Time
		var v aggVal
		if err := rows.Scan(&meter, &bucket, &v.quantity, &v.count); err != nil {
			t.Fatal(err)
		}
		aggs[bucketKey{meter, bucket.Unix()}] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	if err := ownerPool.QueryRow(ctx, `SELECT count(*) FROM usage.events WHERE tenant_id = $1`, tenant).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := ownerPool.QueryRow(ctx, `SELECT count(*) FROM usage.late_events WHERE tenant_id = $1`, tenant).Scan(&late); err != nil {
		t.Fatal(err)
	}
	return aggs, events, late
}

// splitBatches cuts the stream into batches of random size (1..50), like Kafka polls would.
func splitBatches(evs []Event, rng *rand.Rand) [][]Event {
	var out [][]Event
	for i := 0; i < len(evs); {
		n := 1 + rng.Intn(50)
		if i+n > len(evs) {
			n = len(evs) - i
		}
		out = append(out, evs[i:i+n])
		i += n
	}
	return out
}

// withDuplicates injects 1-2 extra copies of roughly 30% of the events.
func withDuplicates(evs []Event, rng *rand.Rand) []Event {
	out := append([]Event(nil), evs...)
	for _, e := range evs {
		if rng.Float64() < 0.3 {
			for c := 0; c < 1+rng.Intn(2); c++ {
				out = append(out, e)
			}
		}
	}
	return out
}

func TestDeterminism(t *testing.T) {
	s, base := testStore(t)
	ctx := context.Background()
	const n = 2000

	events := genEvents(n)
	wantAggs, wantLate := expected(events, s.allowedLateness)

	apply := func(evs []Event) {
		if _, err := s.applyBatch(ctx, evs); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(name, tenant string) {
		gotAggs, gotEvents, gotLate := readState(t, tenant)
		if gotEvents != n {
			t.Fatalf("%s: %d raw events, want %d", name, gotEvents, n)
		}
		if gotLate != wantLate {
			t.Fatalf("%s: %d late events, want %d", name, gotLate, wantLate)
		}
		if len(gotAggs) != len(wantAggs) {
			t.Fatalf("%s: %d aggregate rows, want %d", name, len(gotAggs), len(wantAggs))
		}
		for k, w := range wantAggs {
			if g, ok := gotAggs[k]; !ok || g != w {
				t.Fatalf("%s: aggregate %v = %+v, want %+v", name, k, g, w)
			}
		}
	}

	// Scenario A: everything in order, one batch.
	tA := base + "_a"
	apply(withTenant(events, tA))
	verify("in order", tA)

	// Scenario B: shuffled, with duplicates, split into random batches.
	tB := base + "_b"
	rngB := rand.New(rand.NewSource(7))
	streamB := withDuplicates(withTenant(events, tB), rngB)
	rngB.Shuffle(len(streamB), func(i, j int) { streamB[i], streamB[j] = streamB[j], streamB[i] })
	for _, b := range splitBatches(streamB, rngB) {
		apply(b)
	}
	verify("shuffled + duplicates", tB)

	// Scenario C: different shuffle, plus redelivery of batches
	// (what happens when the consumer crashes before committing the offset).
	tC := base + "_c"
	rngC := rand.New(rand.NewSource(99))
	streamC := withDuplicates(withTenant(events, tC), rngC)
	rngC.Shuffle(len(streamC), func(i, j int) { streamC[i], streamC[j] = streamC[j], streamC[i] })
	batches := splitBatches(streamC, rngC)
	for i, b := range batches {
		apply(b)
		if rngC.Float64() < 0.2 {
			apply(b) // same batch delivered again
		}
		if i >= 2 && rngC.Float64() < 0.1 {
			apply(batches[i-2]) // an older batch replayed after a "restart"
		}
	}
	verify("shuffled + duplicates + redelivery", tC)
}
