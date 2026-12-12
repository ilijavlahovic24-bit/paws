package main

import (
	"context"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
)

type runResult struct {
	Created int `json:"created"`
	Skipped int `json:"skipped"` // invoice for this period already existed
	Failed  int `json:"failed"`
}

type billingRunner struct {
	store *billingStore
	usage usageSource
}

// run creates draft invoices for the period [periodEnd - 1 month, periodEnd) for every
// active subscription. It is idempotent: running it again creates nothing new.
func (r *billingRunner) run(ctx context.Context, periodEnd time.Time) (runResult, error) {
	var res runResult
	periodStart := periodEnd.AddDate(0, -1, 0)

	subs, err := r.store.listDueSubscriptions(ctx, periodStart)
	if err != nil {
		return res, err
	}
	for _, s := range subs {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		created, err := r.billOne(ctx, s, periodStart, periodEnd)
		switch {
		case err != nil:
			// One broken subscription must not stop the others.
			res.Failed++
			log.Printf("billing %s (tenant %s): %v", s.ID, s.TenantID, err)
		case created:
			res.Created++
		default:
			res.Skipped++
		}
	}
	return res, nil
}

// billOne bills one subscription for one period, in three phases:
//  1. read plan and billing history (short transaction)
//  2. ask the aggregator for usage of this period and of the periods to correct (NO transaction open)
//  3. write the invoice (short transaction)
func (r *billingRunner) billOne(ctx context.Context, s dueSub, start, end time.Time) (bool, error) {
	var (
		plan   PricePlan
		exists bool
		prior  []billedPeriod
		billed map[billedKey]billedVal
	)
	err := r.store.inTenantTx(ctx, s.TenantID, func(tx pgx.Tx) error {
		// Fast path: skip the aggregator calls if the invoice is already there.
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM billing.invoices WHERE subscription_id = $1 AND period_start = $2)`,
			s.ID, start).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		var err error
		if plan, err = loadPricePlan(ctx, tx, s.PlanID); err != nil {
			return err
		}
		prior, billed, err = loadBilledHistory(ctx, tx, s.ID, start)
		return err
	})
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}

	usage, err := r.usage.UsageByMeter(ctx, s.TenantID, start, end)
	if err != nil {
		return false, err
	}
	inv, err := ratePlan(plan, usage)
	if err != nil {
		return false, err
	}

	// Late events for already finalized periods become correction lines in this invoice.
	periods := make([]periodUsage, 0, len(prior))
	for _, p := range prior {
		u, err := r.usage.UsageByMeter(ctx, s.TenantID, p.start, p.end)
		if err != nil {
			return false, err
		}
		periods = append(periods, periodUsage{start: p.start, usage: u})
	}
	corr, err := computeCorrections(plan, periods, billed)
	if err != nil {
		return false, err
	}

	var created bool
	err = r.store.inTenantTx(ctx, s.TenantID, func(tx pgx.Tx) error {
		var err error
		created, err = insertInvoice(ctx, tx, s, start, end, inv, corr)
		return err
	})
	return created, err
}
