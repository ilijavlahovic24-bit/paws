package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

func testStore(t *testing.T) (*store, string) {
	t.Helper()
	godotenv.Load("../../.env")
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	tenant := fmt.Sprintf("ten_test_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		for _, tbl := range []string{"events", "aggregates", "late_events"} {
			pool.Exec(ctx, "DELETE FROM usage."+tbl+" WHERE tenant_id = $1", tenant)
		}
		pool.Close()
	})
	return &store{pool: pool, allowedLateness: 24 * time.Hour}, tenant
}

func agg(t *testing.T, s *store, tenant, meter string, bucket time.Time) (qty, cnt int64) {
	t.Helper()
	err := s.pool.QueryRow(context.Background(),
		`SELECT quantity, event_count FROM usage.aggregates
		 WHERE tenant_id = $1 AND meter = $2 AND bucket_start = $3`,
		tenant, meter, bucket).Scan(&qty, &cnt)
	if err != nil {
		t.Fatalf("agregat %s %v: %v", meter, bucket, err)
	}
	return
}

func TestApplyBatch(t *testing.T) {
	s, tenant := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	mk := func(id, meter string, qty int64, at time.Time) Event {
		return Event{TenantID: tenant, EventID: id, Meter: meter, Quantity: qty, EventTime: at, ReceivedAt: now}
	}
	batch := []Event{
		mk("e1", "api_calls", 5, now.Add(-50*time.Minute)), // 11:10
		mk("e2", "api_calls", 3, now.Add(-10*time.Minute)), // 11:50,
		mk("e3", "storage_gb", 7, now.Add(5*time.Minute)),  // 12:05
		mk("e1", "api_calls", 5, now.Add(-50*time.Minute)), // duplicate in same batch
		mk("e4", "api_calls", 2, now.Add(-72*time.Hour)),   // late event (3 days)
	}

	res, err := s.applyBatch(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 4 || res.Duplicates != 1 || res.Late != 1 {
		t.Fatalf("prvi upis: %+v", res)
	}

	h11 := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	h12 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	old := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	check := func() {
		if q, c := agg(t, s, tenant, "api_calls", h11); q != 8 || c != 2 {
			t.Fatalf("api_calls 11h: %d/%d", q, c)
		}
		if q, c := agg(t, s, tenant, "storage_gb", h12); q != 7 || c != 1 {
			t.Fatalf("storage 12h: %d/%d", q, c)
		}
		if q, c := agg(t, s, tenant, "api_calls", old); q != 2 || c != 1 {
			t.Fatalf("kasni prozor: %d/%d", q, c)
		}
	}
	check()

	// Reprocessing the same batch (eg Kafka delivers messages twice): nothing changes.
	res, err = s.applyBatch(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 0 || res.Duplicates != 5 || res.Late != 0 {
		t.Fatalf("drugi upis: %+v", res)
	}
	check()

	var lateRows int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM usage.late_events WHERE tenant_id = $1`, tenant).Scan(&lateRows)
	if lateRows != 1 {
		t.Fatalf("late_events: %d", lateRows)
	}
}
