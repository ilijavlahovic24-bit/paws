package main

import (
	"context"
	"testing"
	"time"
)

func TestRLSIsolation(t *testing.T) {
	s, tenantA := testStore(t)
	tenantB := tenantA + "_b" // cleanup in testStore also removes "<tenant>%"
	ctx := context.Background()
	now := time.Now().UTC()

	mk := func(tenant, id string) Event {
		return Event{TenantID: tenant, EventID: id, Meter: "api_calls", Quantity: 1, EventTime: now, ReceivedAt: now}
	}
	// Two tenants in one batch (also exercises the per-tenant grouping).
	if _, err := s.applyBatch(ctx, []Event{mk(tenantA, "a1"), mk(tenantB, "b1")}); err != nil {
		t.Fatal(err)
	}

	// count returns how many events the app role sees for the given tenant context.
	// An empty tenant means "no tenant context set".
	count := func(tenant string) int {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if tenant != "" {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM usage.events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if n := count(tenantA); n != 1 {
		t.Fatalf("tenant A sees %d rows, want 1", n)
	}
	if n := count(tenantB); n != 1 {
		t.Fatalf("tenant B sees %d rows, want 1", n)
	}
	if n := count(""); n != 0 {
		t.Fatalf("without tenant context %d rows are visible, want 0", n)
	}

	// Writing a row that belongs to another tenant must be rejected by RLS.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantA)
	_, err = tx.Exec(ctx,
		`INSERT INTO usage.events (tenant_id, event_id, meter, quantity, event_time, received_at)
		 VALUES ($1, 'x1', 'api_calls', 1, now(), now())`, tenantB)
	if err == nil {
		t.Fatal("insert into another tenant succeeded, RLS is not working")
	}
}
