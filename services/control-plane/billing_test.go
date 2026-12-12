package main

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

// fakeUsage replaces the gRPC call to the aggregator.
type fakeUsage struct {
	usage map[string]int64
	calls atomic.Int32
}

func (f *fakeUsage) UsageByMeter(ctx context.Context, tenantID string, from, to time.Time) (map[string]int64, error) {
	f.calls.Add(1)
	return f.usage, nil
}

func testBilling(t *testing.T) (*billingStore, *pgxpool.Pool) {
	t.Helper()
	godotenv.Load("../../.env")
	ownerDSN, appDSN := os.Getenv("DATABASE_URL"), os.Getenv("APP_DATABASE_URL")
	if ownerDSN == "" || appDSN == "" {
		t.Skip("DATABASE_URL / APP_DATABASE_URL not set")
	}
	ctx := context.Background()
	owner, err := pgxpool.New(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	app, err := pgxpool.New(ctx, appDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close(); app.Close() }) // runs last (cleanups are LIFO)
	return &billingStore{app: app, owner: owner}, owner
}

// newTestTenant creates a tenant and removes it with all its billing rows after the test.
func newTestTenant(t *testing.T, owner *pgxpool.Pool) string {
	t.Helper()
	ctx := context.Background()
	id, err := createTenant(ctx, owner, "billing-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, tbl := range []string{"invoice_lines", "invoices", "subscriptions", "plan_prices", "plans", "meters"} {
			owner.Exec(ctx, "DELETE FROM billing."+tbl+" WHERE tenant_id = $1", id)
		}
		owner.Exec(ctx, "DELETE FROM control.tenants WHERE id = $1", id)
	})
	return id
}

// fixture: tenant + meter "api_calls" + plan (base fee 49.00, apiTiers) + subscription from 2026-11-01.
func fixture(t *testing.T, bs *billingStore, owner *pgxpool.Pool) dueSub {
	t.Helper()
	ctx := context.Background()
	tenant := newTestTenant(t, owner)

	if _, err := bs.createMeter(ctx, tenant, "api_calls", "call", "sum"); err != nil {
		t.Fatal(err)
	}
	planID, err := bs.createPlan(ctx, tenant, PlanInput{
		Name: "pro", Currency: "USD", BaseFee: 4900,
		Prices: []PriceInput{{Meter: "api_calls", Tiers: apiTiers}},
	})
	if err != nil {
		t.Fatal(err)
	}
	subID, err := bs.createSubscription(ctx, tenant, planID, "monthly", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return dueSub{ID: subID, TenantID: tenant, PlanID: planID}
}

var (
	novStart = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	decStart = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
)

func TestBillingRunIdempotent(t *testing.T) {
	bs, owner := testBilling(t)
	ctx := context.Background()
	sub := fixture(t, bs, owner)

	fu := &fakeUsage{usage: map[string]int64{"api_calls": 25000}}
	runner := &billingRunner{store: bs, usage: fu}

	created, err := runner.billOne(ctx, sub, novStart, decStart)
	if err != nil || !created {
		t.Fatalf("first run: created=%v err=%v", created, err)
	}
	created, err = runner.billOne(ctx, sub, novStart, decStart)
	if err != nil || created {
		t.Fatalf("second run must not create anything: created=%v err=%v", created, err)
	}
	if n := fu.calls.Load(); n != 1 {
		t.Fatalf("aggregator was called %d times, want 1 (second run must skip early)", n)
	}

	var total int64
	var status string
	err = owner.QueryRow(ctx,
		`SELECT total, status FROM billing.invoices WHERE subscription_id = $1 AND period_start = $2`,
		sub.ID, novStart).Scan(&total, &status)
	if err != nil {
		t.Fatal(err)
	}
	if total != 12400 || status != "draft" { // 4900 base + 7500 usage
		t.Fatalf("invoice: total=%d status=%s", total, status)
	}
	var lines, lineSum int64
	owner.QueryRow(ctx,
		`SELECT count(*), sum(amount) FROM billing.invoice_lines l
		  JOIN billing.invoices i ON i.id = l.invoice_id WHERE i.subscription_id = $1`,
		sub.ID).Scan(&lines, &lineSum)
	if lines != 2 || lineSum != total {
		t.Fatalf("lines=%d sum=%d, want 2 lines adding up to %d", lines, lineSum, total)
	}
}

func TestBillingRunConcurrent(t *testing.T) {
	bs, owner := testBilling(t)
	ctx := context.Background()
	sub := fixture(t, bs, owner)
	runner := &billingRunner{store: bs, usage: &fakeUsage{usage: map[string]int64{"api_calls": 25000}}}

	var created atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := runner.billOne(ctx, sub, novStart, decStart)
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				created.Add(1)
			}
		}()
	}
	wg.Wait()

	if n := created.Load(); n != 1 {
		t.Fatalf("%d goroutines created an invoice, want exactly 1", n)
	}
	var invoices, lines int
	owner.QueryRow(ctx, `SELECT count(*) FROM billing.invoices WHERE subscription_id = $1`, sub.ID).Scan(&invoices)
	owner.QueryRow(ctx,
		`SELECT count(*) FROM billing.invoice_lines l JOIN billing.invoices i ON i.id = l.invoice_id
		  WHERE i.subscription_id = $1`, sub.ID).Scan(&lines)
	if invoices != 1 || lines != 2 {
		t.Fatalf("invoices=%d lines=%d, want 1 and 2", invoices, lines)
	}
}

func TestBillingValidation(t *testing.T) {
	bs, owner := testBilling(t)
	ctx := context.Background()
	a := fixture(t, bs, owner)
	tenantB := newTestTenant(t, owner)

	if _, err := bs.createMeter(ctx, a.TenantID, "Bad Name", "call", "sum"); !errors.Is(err, errBadRequest) {
		t.Fatalf("bad meter name: %v", err)
	}
	if _, err := bs.createMeter(ctx, a.TenantID, "api_calls", "call", "sum"); !errors.Is(err, errConflict) {
		t.Fatalf("duplicate meter: %v", err)
	}
	if _, err := bs.createPlan(ctx, a.TenantID, PlanInput{
		Name: "x", Currency: "USD",
		Prices: []PriceInput{{Meter: "nope", Tiers: apiTiers}},
	}); !errors.Is(err, errBadRequest) {
		t.Fatalf("unknown meter: %v", err)
	}
	if _, err := bs.createPlan(ctx, a.TenantID, PlanInput{
		Name: "y", Currency: "USD",
		Prices: []PriceInput{{Meter: "api_calls", Tiers: []Tier{{nil, 1}, {nil, 2}}}},
	}); !errors.Is(err, errBadRequest) {
		t.Fatalf("invalid tiers: %v", err)
	}
	if _, err := bs.createSubscription(ctx, a.TenantID, a.PlanID, "monthly", time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)); !errors.Is(err, errBadRequest) {
		t.Fatalf("start not first of month: %v", err)
	}
	if _, err := bs.createSubscription(ctx, a.TenantID, a.PlanID, "monthly", novStart); !errors.Is(err, errConflict) {
		t.Fatalf("second active subscription for the same plan: %v", err)
	}
	// Another tenant must not be able to subscribe to tenant A's plan.
	if _, err := bs.createSubscription(ctx, tenantB, a.PlanID, "monthly", novStart); !errors.Is(err, errNotFound) {
		t.Fatalf("cross-tenant plan: %v", err)
	}
}
