package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	errConflict   = errors.New("already exists")
	errNotFound   = errors.New("not found")
	errBadRequest = errors.New("bad request")
)

var (
	nameRe     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
)

func badf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errBadRequest, fmt.Sprintf(format, a...))
}

func newID(prefix string) (string, error) {
	s, err := randomHex(8)
	if err != nil {
		return "", err
	}
	return prefix + s, nil
}

// pgCode returns the SQLSTATE of a Postgres error ("" if it is not one).
func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

type billingStore struct {
	app   *pgxpool.Pool // non-owner role: Row-Level Security applies
	owner *pgxpool.Pool // owner: only for cross-tenant admin reads
}

// inTenantTx runs fn in one transaction scoped to a tenant (RLS context).
func (b *billingStore) inTenantTx(ctx context.Context, tenantID string, fn func(pgx.Tx) error) error {
	tx, err := b.app.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (b *billingStore) createMeter(ctx context.Context, tenantID, name, unit, aggregation string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", badf("meter name must match %s", nameRe)
	}
	if unit == "" || len(unit) > 32 {
		return "", badf("unit is required (max 32 characters)")
	}
	if aggregation != "sum" {
		return "", badf(`aggregation must be "sum"`)
	}
	id, err := newID("mtr_")
	if err != nil {
		return "", err
	}
	err = b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO billing.meters (id, tenant_id, name, unit, aggregation) VALUES ($1, $2, $3, $4, $5)`,
			id, tenantID, name, unit, aggregation)
		return err
	})
	if pgCode(err) == "23505" { // unique_violation
		return "", errConflict
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

type PriceInput struct {
	Meter string `json:"meter"`
	Tiers []Tier `json:"tiers"`
}

type PlanInput struct {
	Name     string       `json:"name"`
	Currency string       `json:"currency"`
	BaseFee  int64        `json:"base_fee"` // minor units
	Prices   []PriceInput `json:"prices"`
}

func (b *billingStore) createPlan(ctx context.Context, tenantID string, in PlanInput) (string, error) {
	if in.Name == "" || len(in.Name) > 64 {
		return "", badf("plan name is required (max 64 characters)")
	}
	if !currencyRe.MatchString(in.Currency) {
		return "", badf("currency must be a 3-letter uppercase code")
	}
	if in.BaseFee < 0 {
		return "", badf("base_fee must be >= 0")
	}
	seen := make(map[string]bool)
	for _, p := range in.Prices {
		if seen[p.Meter] {
			return "", badf("duplicate meter %q in prices", p.Meter)
		}
		seen[p.Meter] = true
		if err := validateTiers(p.Tiers); err != nil {
			return "", badf("meter %q: %v", p.Meter, err)
		}
	}

	id, err := newID("pln_")
	if err != nil {
		return "", err
	}
	err = b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO billing.plans (id, tenant_id, name, currency, base_fee) VALUES ($1, $2, $3, $4, $5)`,
			id, tenantID, in.Name, in.Currency, in.BaseFee); err != nil {
			return err
		}
		for _, p := range in.Prices {
			var meterID string
			err := tx.QueryRow(ctx,
				`SELECT id FROM billing.meters WHERE tenant_id = $1 AND name = $2`,
				tenantID, p.Meter).Scan(&meterID)
			if errors.Is(err, pgx.ErrNoRows) {
				return badf("unknown meter %q (create it first)", p.Meter)
			}
			if err != nil {
				return err
			}
			tiers, err := json.Marshal(p.Tiers)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO billing.plan_prices (plan_id, meter_id, tenant_id, tiers) VALUES ($1, $2, $3, $4)`,
				id, meterID, tenantID, tiers); err != nil {
				return err
			}
		}
		return nil
	})
	if pgCode(err) == "23505" {
		return "", errConflict
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

func (b *billingStore) createSubscription(ctx context.Context, tenantID, planID, period string, start time.Time) (string, error) {
	if period != "monthly" {
		return "", badf(`period must be "monthly"`)
	}
	if start.Day() != 1 {
		return "", badf("start must be the first day of a month")
	}
	id, err := newID("sub_")
	if err != nil {
		return "", err
	}
	err = b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO billing.subscriptions (id, tenant_id, plan_id, period, start_date)
			 VALUES ($1, $2, $3, $4, $5)`,
			id, tenantID, planID, period, start)
		return err
	})
	switch pgCode(err) {
	case "23505": // an active subscription for this plan already exists
		return "", errConflict
	case "23503": // foreign_key_violation: no such plan for this tenant
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

// ---- helpers for the billing run ----

type dueSub struct {
	ID       string
	TenantID string
	PlanID   string
}

// listDueSubscriptions reads across all tenants, so it must use the owner pool.
func (b *billingStore) listDueSubscriptions(ctx context.Context, periodStart time.Time) ([]dueSub, error) {
	rows, err := b.owner.Query(ctx,
		`SELECT id, tenant_id, plan_id FROM billing.subscriptions
		  WHERE status = 'active' AND start_date <= $1
		  ORDER BY tenant_id, id`, periodStart)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dueSub
	for rows.Next() {
		var s dueSub
		if err := rows.Scan(&s.ID, &s.TenantID, &s.PlanID); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// loadPricePlan reads a plan and its prices inside a tenant transaction.
func loadPricePlan(ctx context.Context, tx pgx.Tx, planID string) (PricePlan, error) {
	var plan PricePlan
	if err := tx.QueryRow(ctx,
		`SELECT currency, base_fee FROM billing.plans WHERE id = $1`, planID).
		Scan(&plan.Currency, &plan.BaseFee); err != nil {
		return plan, err
	}
	rows, err := tx.Query(ctx,
		`SELECT m.name, pp.tiers
		   FROM billing.plan_prices pp JOIN billing.meters m ON m.id = pp.meter_id
		  WHERE pp.plan_id = $1 ORDER BY m.name`, planID)
	if err != nil {
		return plan, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var raw []byte
		if err := rows.Scan(&name, &raw); err != nil {
			return plan, err
		}
		var tiers []Tier
		if err := json.Unmarshal(raw, &tiers); err != nil {
			return plan, err
		}
		plan.Prices = append(plan.Prices, MeterPrice{Meter: name, Tiers: tiers})
	}
	return plan, rows.Err()
}

type billedPeriod struct{ start, end time.Time }

// loadBilledHistory returns the last finalized periods of a subscription (oldest first)
// and everything already billed per (period, meter): the original usage line plus
// all corrections from later invoices (drafts included, so nothing is billed twice).
func loadBilledHistory(ctx context.Context, tx pgx.Tx, subID string, before time.Time) ([]billedPeriod, map[billedKey]billedVal, error) {
	rows, err := tx.Query(ctx,
		`SELECT period_start, period_end FROM billing.invoices
		  WHERE subscription_id = $1 AND status = 'finalized' AND period_start < $2
		  ORDER BY period_start DESC LIMIT $3`, subID, before, correctionLookback)
	if err != nil {
		return nil, nil, err
	}
	var periods []billedPeriod
	for rows.Next() {
		var p billedPeriod
		if err := rows.Scan(&p.start, &p.end); err != nil {
			rows.Close()
			return nil, nil, err
		}
		p.start, p.end = p.start.UTC(), p.end.UTC()
		periods = append(periods, p)
	}
	rows.Close() // must be closed before the next query on the same transaction
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for i, j := 0, len(periods)-1; i < j; i, j = i+1, j-1 { // oldest first
		periods[i], periods[j] = periods[j], periods[i]
	}

	billed := make(map[billedKey]billedVal)
	if len(periods) == 0 {
		return periods, billed, nil
	}
	rows, err = tx.Query(ctx,
		`SELECT COALESCE(l.corrects_period_start, i.period_start), l.meter,
		        SUM(l.quantity)::bigint, SUM(l.amount)::bigint
		   FROM billing.invoice_lines l JOIN billing.invoices i ON i.id = l.invoice_id
		  WHERE i.subscription_id = $1 AND l.kind IN ('usage', 'correction') AND l.meter IS NOT NULL
		  GROUP BY 1, 2`, subID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var period time.Time
		var meter string
		var v billedVal
		if err := rows.Scan(&period, &meter, &v.quantity, &v.amount); err != nil {
			return nil, nil, err
		}
		billed[billedKey{period.Unix(), meter}] = v
	}
	return periods, billed, rows.Err()
}

type lineRow struct {
	kind     string
	meter    *string
	desc     string
	qty      int64
	amount   int64
	tiers    []byte
	corrects *time.Time
}

// insertInvoice writes a draft invoice with its lines (rated lines first, then corrections).
// It returns false if an invoice for (subscription, period_start) already exists: the
// idempotency key lives in the database (UNIQUE), so even concurrent runs cannot duplicate it.
func insertInvoice(ctx context.Context, tx pgx.Tx, s dueSub, start, end time.Time, inv RatedInvoice, corr []correctionLine) (bool, error) {
	total := inv.Total
	for _, c := range corr {
		var err error
		if total, err = addSigned(total, c.Amount); err != nil {
			return false, err
		}
	}

	id, err := newID("inv_")
	if err != nil {
		return false, err
	}
	var got string
	err = tx.QueryRow(ctx,
		`INSERT INTO billing.invoices (id, tenant_id, subscription_id, period_start, period_end, currency, total)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (subscription_id, period_start) DO NOTHING
		 RETURNING id`,
		id, s.TenantID, s.ID, start, end, inv.Currency, total).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // somebody else created it first
	}
	if err != nil {
		return false, err
	}

	rows := make([]lineRow, 0, len(inv.Lines)+len(corr))
	for _, l := range inv.Lines {
		r := lineRow{kind: "base_fee", desc: l.Description, qty: l.Quantity, amount: l.Amount}
		if l.Meter != "" {
			m := l.Meter
			r.kind, r.meter = "usage", &m
		}
		if len(l.Tiers) > 0 {
			if r.tiers, err = json.Marshal(l.Tiers); err != nil {
				return false, err
			}
		}
		rows = append(rows, r)
	}
	for _, c := range corr {
		m, p := c.Meter, c.Period
		rows = append(rows, lineRow{kind: "correction", meter: &m, desc: c.Description,
			qty: c.Quantity, amount: c.Amount, corrects: &p})
	}
	if len(rows) == 0 {
		return true, nil
	}

	batch := &pgx.Batch{}
	for i, r := range rows {
		batch.Queue(
			`INSERT INTO billing.invoice_lines
			   (invoice_id, line_no, tenant_id, kind, meter, description, quantity, amount, tiers, corrects_period_start)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			id, i+1, s.TenantID, r.kind, r.meter, r.desc, r.qty, r.amount, r.tiers, r.corrects)
	}
	br := tx.SendBatch(ctx, batch)
	for range rows {
		if _, err := br.Exec(); err != nil {
			br.Close()
			return false, err
		}
	}
	if err := br.Close(); err != nil {
		return false, err
	}
	return true, nil
}
