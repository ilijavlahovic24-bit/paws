package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestGetUsage(t *testing.T) {
	s, tenantA := testStore(t)
	tenantB := tenantA + "_b" // removed by testStore cleanup too
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 10, h, m, 0, 0, time.UTC) }

	mk := func(tenant, id, meter string, qty int64, ts time.Time) Event {
		return Event{TenantID: tenant, EventID: id, Meter: meter, Quantity: qty, EventTime: ts, ReceivedAt: now}
	}
	_, err := s.applyBatch(ctx, []Event{
		mk(tenantA, "a1", "api_calls", 5, at(11, 10)),
		mk(tenantA, "a2", "api_calls", 3, at(11, 50)),
		mk(tenantA, "a3", "storage_gb", 7, at(12, 5)),
		mk(tenantA, "a4", "api_calls", 2, at(13, 20)),
		mk(tenantB, "b1", "api_calls", 100, at(11, 30)),
	})
	if err != nil {
		t.Fatal(err)
	}

	// All meters, [11:00, 13:00): the 13:00 bucket must be excluded (half-open range).
	got, err := s.getUsage(ctx, tenantA, "", at(11, 0), at(13, 0))
	if err != nil {
		t.Fatal(err)
	}
	want := []usageBucket{
		{"api_calls", at(11, 0), 8, 2},
		{"storage_gb", at(12, 0), 7, 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("bucket %d: got %+v, want %+v", i, got[i], want[i])
		}
	}

	// Meter filter.
	got, err = s.getUsage(ctx, tenantA, "api_calls", at(0, 0), at(23, 0))
	if err != nil || len(got) != 2 {
		t.Fatalf("meter filter: %+v %v", got, err)
	}

	// Tenant isolation: tenant B sees only its own bucket.
	got, err = s.getUsage(ctx, tenantB, "", at(0, 0), at(23, 0))
	if err != nil || len(got) != 1 || got[0].Quantity != 100 {
		t.Fatalf("tenant B: %+v %v", got, err)
	}

	// Validation.
	if _, err := s.getUsage(ctx, tenantA, "", at(13, 0), at(11, 0)); !errors.Is(err, errInvalidQuery) {
		t.Fatalf("reversed range: %v", err)
	}
	if _, err := s.getUsage(ctx, "", "", at(11, 0), at(13, 0)); !errors.Is(err, errInvalidQuery) {
		t.Fatalf("empty tenant: %v", err)
	}
	if _, err := s.getUsage(ctx, tenantA, "", at(0, 0), at(0, 0).Add(400*24*time.Hour)); !errors.Is(err, errInvalidQuery) {
		t.Fatalf("too wide range: %v", err)
	}
}
