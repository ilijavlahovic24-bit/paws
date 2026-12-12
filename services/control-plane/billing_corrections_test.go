package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// fakeRangeUsage returns different usage for different periods (keyed by period start),
// so a test can change the usage of an already billed period ("late events arrived").
type fakeRangeUsage struct {
	mu      sync.Mutex
	byStart map[int64]map[string]int64
}

func newFakeRange() *fakeRangeUsage { return &fakeRangeUsage{byStart: map[int64]map[string]int64{}} }

func (f *fakeRangeUsage) set(start time.Time, u map[string]int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byStart[start.Unix()] = u
}

func (f *fakeRangeUsage) UsageByMeter(ctx context.Context, tenantID string, from, to time.Time) (map[string]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int64{}
	for k, v := range f.byStart[from.Unix()] {
		out[k] = v
	}
	return out, nil
}

func invoiceIDFor(t *testing.T, owner *pgxpool.Pool, subID string, start time.Time) string {
	t.Helper()
	var id string
	err := owner.QueryRow(context.Background(),
		`SELECT id FROM billing.invoices WHERE subscription_id = $1 AND period_start = $2`, subID, start).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCorrectionsAndImmutability(t *testing.T) {
	bs, owner := testBilling(t)
	ctx := context.Background()
	sub := fixture(t, bs, owner) // subscription from 2026-11-01, plan: base fee 49.00 + apiTiers
	janStart := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	febStart := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)

	fu := newFakeRange()
	runner := &billingRunner{store: bs, usage: fu}

	// --- November: 25000 calls => 4900 + 7500 = 12400, then finalize.
	fu.set(novStart, map[string]int64{"api_calls": 25000})
	fu.set(decStart, map[string]int64{"api_calls": 2000})
	if created, err := runner.billOne(ctx, sub, novStart, decStart); err != nil || !created {
		t.Fatalf("november: created=%v err=%v", created, err)
	}
	novInv := invoiceIDFor(t, owner, sub.ID, novStart)
	if err := bs.finalizeInvoice(ctx, sub.TenantID, novInv); err != nil {
		t.Fatal(err)
	}
	if err := bs.finalizeInvoice(ctx, sub.TenantID, novInv); err != nil {
		t.Fatalf("finalize must be idempotent: %v", err)
	}

	// --- Immutability: the database itself rejects changes to a finalized invoice.
	err := bs.inTenantTx(ctx, sub.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE billing.invoices SET total = 0 WHERE id = $1`, novInv)
		return err
	})
	if pgCode(err) != "23000" {
		t.Fatalf("update of a finalized invoice must fail with 23000, got %v", err)
	}
	err = bs.inTenantTx(ctx, sub.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO billing.invoice_lines (invoice_id, line_no, tenant_id, kind, description, quantity, amount)
			 VALUES ($1, 99, $2, 'base_fee', 'sneaky', 1, 1)`, novInv, sub.TenantID)
		return err
	})
	if pgCode(err) != "23000" {
		t.Fatalf("new line on a finalized invoice must fail with 23000, got %v", err)
	}

	// --- Late events: November usage grows to 30000 after the invoice was finalized.
	fu.set(novStart, map[string]int64{"api_calls": 30000})
	if created, err := runner.billOne(ctx, sub, decStart, janStart); err != nil || !created {
		t.Fatalf("december: created=%v err=%v", created, err)
	}
	decInv := invoiceIDFor(t, owner, sub.ID, decStart)

	var total, lines int64
	owner.QueryRow(ctx, `SELECT total FROM billing.invoices WHERE id = $1`, decInv).Scan(&total)
	owner.QueryRow(ctx, `SELECT count(*) FROM billing.invoice_lines WHERE invoice_id = $1`, decInv).Scan(&lines)
	// base 4900 + december usage 500 (2000 calls) + correction 1000 (+5000 calls in November)
	if total != 6400 || lines != 3 {
		t.Fatalf("december invoice: total=%d lines=%d, want 6400 and 3", total, lines)
	}
	var cQty, cAmt int64
	var cPeriod time.Time
	err = owner.QueryRow(ctx,
		`SELECT quantity, amount, corrects_period_start FROM billing.invoice_lines
		  WHERE invoice_id = $1 AND kind = 'correction'`, decInv).Scan(&cQty, &cAmt, &cPeriod)
	if err != nil {
		t.Fatal(err)
	}
	if cQty != 5000 || cAmt != 1000 || !cPeriod.Equal(novStart) {
		t.Fatalf("correction: qty=%d amount=%d period=%v", cQty, cAmt, cPeriod)
	}
	if err := bs.finalizeInvoice(ctx, sub.TenantID, decInv); err != nil {
		t.Fatal(err)
	}

	// --- January: nothing new arrived, so nothing is corrected again (no double counting).
	if created, err := runner.billOne(ctx, sub, janStart, febStart); err != nil || !created {
		t.Fatalf("january: created=%v err=%v", created, err)
	}
	janInv := invoiceIDFor(t, owner, sub.ID, janStart)
	var corrections int
	owner.QueryRow(ctx, `SELECT total FROM billing.invoices WHERE id = $1`, janInv).Scan(&total)
	owner.QueryRow(ctx, `SELECT count(*) FROM billing.invoice_lines WHERE invoice_id = $1 AND kind = 'correction'`, janInv).Scan(&corrections)
	if total != 4900 || corrections != 0 {
		t.Fatalf("january: total=%d corrections=%d, want 4900 and 0", total, corrections)
	}
}
