package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type InvoiceSummary struct {
	ID             string     `json:"id"`
	SubscriptionID string     `json:"subscription_id"`
	PeriodStart    time.Time  `json:"period_start"`
	PeriodEnd      time.Time  `json:"period_end"`
	Currency       string     `json:"currency"`
	Status         string     `json:"status"`
	Total          int64      `json:"total"` // minor units
	FinalizedAt    *time.Time `json:"finalized_at,omitempty"`
}

type InvoiceLineView struct {
	LineNo              int             `json:"line_no"`
	Kind                string          `json:"kind"`
	Meter               *string         `json:"meter,omitempty"`
	Description         string          `json:"description"`
	Quantity            int64           `json:"quantity"`
	Amount              int64           `json:"amount"`
	CorrectsPeriodStart *time.Time      `json:"corrects_period_start,omitempty"`
	Tiers               json.RawMessage `json:"tiers,omitempty"`
}

type InvoiceDetail struct {
	InvoiceSummary
	Lines []InvoiceLineView `json:"lines"`
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func scanSummary(row pgx.Row) (InvoiceSummary, error) {
	var s InvoiceSummary
	err := row.Scan(&s.ID, &s.SubscriptionID, &s.PeriodStart, &s.PeriodEnd, &s.Currency, &s.Status, &s.Total, &s.FinalizedAt)
	s.PeriodStart, s.PeriodEnd, s.FinalizedAt = s.PeriodStart.UTC(), s.PeriodEnd.UTC(), utcPtr(s.FinalizedAt)
	return s, err
}

const summaryCols = `id, subscription_id, period_start, period_end, currency, status, total, finalized_at`

func (b *billingStore) listInvoices(ctx context.Context, tenantID string) ([]InvoiceSummary, error) {
	out := []InvoiceSummary{}
	err := b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		// tenant_id filter is redundant with RLS on purpose (defense in depth).
		rows, err := tx.Query(ctx,
			`SELECT `+summaryCols+` FROM billing.invoices
			  WHERE tenant_id = $1 ORDER BY period_start DESC, id LIMIT 100`, tenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			s, err := scanSummary(rows)
			if err != nil {
				return err
			}
			out = append(out, s)
		}
		return rows.Err()
	})
	return out, err
}

func (b *billingStore) getInvoice(ctx context.Context, tenantID, invoiceID string) (InvoiceDetail, error) {
	var d InvoiceDetail
	err := b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		d.InvoiceSummary, err = scanSummary(tx.QueryRow(ctx,
			`SELECT `+summaryCols+` FROM billing.invoices WHERE id = $1 AND tenant_id = $2`, invoiceID, tenantID))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound // also what another tenant's invoice looks like
		}
		if err != nil {
			return err
		}

		rows, err := tx.Query(ctx,
			`SELECT line_no, kind, meter, description, quantity, amount, corrects_period_start, tiers
			   FROM billing.invoice_lines WHERE invoice_id = $1 ORDER BY line_no`, invoiceID)
		if err != nil {
			return err
		}
		defer rows.Close()
		d.Lines = []InvoiceLineView{}
		for rows.Next() {
			var l InvoiceLineView
			var tiers []byte
			if err := rows.Scan(&l.LineNo, &l.Kind, &l.Meter, &l.Description, &l.Quantity, &l.Amount,
				&l.CorrectsPeriodStart, &tiers); err != nil {
				return err
			}
			l.CorrectsPeriodStart = utcPtr(l.CorrectsPeriodStart)
			if len(tiers) > 0 {
				l.Tiers = json.RawMessage(tiers)
			}
			d.Lines = append(d.Lines, l)
		}
		return rows.Err()
	})
	return d, err
}

// tenantOfInvoice looks up the owner of an invoice. Cross-tenant, so it uses the owner pool;
// the actual write afterwards still goes through RLS.
func (b *billingStore) tenantOfInvoice(ctx context.Context, invoiceID string) (string, error) {
	var tenantID string
	err := b.owner.QueryRow(ctx, `SELECT tenant_id FROM billing.invoices WHERE id = $1`, invoiceID).Scan(&tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound
	}
	return tenantID, err
}

// finalizeInvoice moves draft -> finalized. Idempotent: finalizing a finalized invoice is a no-op.
func (b *billingStore) finalizeInvoice(ctx context.Context, tenantID, invoiceID string) error {
	return b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var status string
		var total int64
		// FOR UPDATE locks the row, so two concurrent finalizations are serialized.
		err := tx.QueryRow(ctx,
			`SELECT status, total FROM billing.invoices WHERE id = $1 FOR UPDATE`, invoiceID).Scan(&status, &total)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if status == "finalized" {
			return nil
		}

		// Invariant: the invoice total equals the sum of its lines.
		var sum int64
		if err := tx.QueryRow(ctx,
			`SELECT COALESCE(SUM(amount), 0)::bigint FROM billing.invoice_lines WHERE invoice_id = $1`,
			invoiceID).Scan(&sum); err != nil {
			return err
		}
		if sum != total {
			return fmt.Errorf("invoice %s: lines add up to %d but total is %d", invoiceID, sum, total)
		}

		_, err = tx.Exec(ctx,
			`UPDATE billing.invoices SET status = 'finalized', finalized_at = now() WHERE id = $1`, invoiceID)
		return err
	})
}

// tenantName is the customer name printed on the invoice. Cross-tenant table, so the owner pool.
func (b *billingStore) tenantName(ctx context.Context, tenantID string) (string, error) {
	var name string
	err := b.owner.QueryRow(ctx, `SELECT name FROM control.tenants WHERE id = $1`, tenantID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound
	}
	return name, err
}
