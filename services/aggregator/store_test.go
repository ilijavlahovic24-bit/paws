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

// ownerPool connects as the table owner, which bypasses RLS. Tests use it only
// for verification queries and cleanup; the store under test uses the app role.
var ownerPool *pgxpool.Pool

// testStore returns a store connected as the non-owner app role (RLS applies)
// and a unique tenant ID. Rows of that tenant (and of "<tenant>_b") are removed
// after the test.
func testStore(t *testing.T) (*store, string) {
	t.Helper()
	godotenv.Load("../../.env")
	ownerDSN, appDSN := os.Getenv("DATABASE_URL"), os.Getenv("APP_DATABASE_URL")
	if ownerDSN == "" || appDSN == "" {
		t.Skip("DATABASE_URL / APP_DATABASE_URL not set")
	}

	ctx := context.Background()
	var err error
	if ownerPool, err = pgxpool.New(ctx, ownerDSN); err != nil {
		t.Fatal(err)
	}
	appPool, err := pgxpool.New(ctx, appDSN)
	if err != nil {
		t.Fatal(err)
	}

	tenant := fmt.Sprintf("ten_test_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		for _, tbl := range []string{"events", "aggregates", "late_events"} {
			ownerPool.Exec(ctx, "DELETE FROM usage."+tbl+" WHERE tenant_id LIKE $1", tenant+"%")
		}
		ownerPool.Close()
		appPool.Close()
	})
	return &store{pool: appPool, allowedLateness: 24 * time.Hour}, tenant
}

// agg reads one aggregate row (through the owner pool, so no tenant context is needed).
func agg(t *testing.T, s *store, tenant, meter string, bucket time.Time) (qty, cnt int64) {
	t.Helper()
	err := ownerPool.QueryRow(context.Background(),
		`SELECT quantity, event_count FROM usage.aggregates
		 WHERE tenant_id = $1 AND meter = $2 AND bucket_start = $3`,
		tenant, meter, bucket).Scan(&qty, &cnt)
	if err != nil {
		t.Fatalf("aggregate %s %v: %v", meter, bucket, err)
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
		mk("e2", "api_calls", 3, now.Add(-10*time.Minute)), // 11:50, same hour as e1
		mk("e3", "storage_gb", 7, now.Add(5*time.Minute)),  // 12:05
		mk("e1", "api_calls", 5, now.Add(-50*time.Minute)), // duplicate inside the same batch
		mk("e4", "api_calls", 2, now.Add(-72*time.Hour)),   // late event (3 days old)
	}

	res, err := s.applyBatch(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 4 || res.Duplicates != 1 || res.Late != 1 {
		t.Fatalf("first apply: %+v", res)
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
			t.Fatalf("late window: %d/%d", q, c)
		}
	}
	check()

	// Re-applying the same batch (e.g. Kafka delivers the messages twice) must change nothing.
	res, err = s.applyBatch(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 0 || res.Duplicates != 5 || res.Late != 0 {
		t.Fatalf("second apply: %+v", res)
	}
	check()

	var lateRows int
	ownerPool.QueryRow(ctx, `SELECT count(*) FROM usage.late_events WHERE tenant_id = $1`, tenant).Scan(&lateRows)
	if lateRows != 1 {
		t.Fatalf("late_events: %d", lateRows)
	}
}
