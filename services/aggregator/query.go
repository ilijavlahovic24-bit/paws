package main

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxQueryRange = 366 * 24 * time.Hour

var errInvalidQuery = errors.New("invalid query")

type usageBucket struct {
	Meter       string
	BucketStart time.Time
	Quantity    int64
	EventCount  int64
}

// getUsage returns hourly buckets of one tenant in the half-open range [from, to).
// An empty meter means all meters.
func (s *store) getUsage(ctx context.Context, tenantID, meter string, from, to time.Time) ([]usageBucket, error) {
	if tenantID == "" || !from.Before(to) || to.Sub(from) > maxQueryRange {
		return nil, errInvalidQuery
	}

	// Read-only transaction with the tenant context, so RLS filters the rows.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID); err != nil {
		return nil, err
	}

	// The tenant_id filter is redundant with RLS on purpose (defense in depth),
	// and it lets the planner use the primary key index (tenant_id, meter, bucket_start).
	rows, err := tx.Query(ctx,
		`SELECT meter, bucket_start, quantity, event_count
		   FROM usage.aggregates
		  WHERE tenant_id = $1
		    AND ($2 = '' OR meter = $2)
		    AND bucket_start >= $3 AND bucket_start < $4
		  ORDER BY meter, bucket_start`,
		tenantID, meter, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []usageBucket
	for rows.Next() {
		var b usageBucket
		if err := rows.Scan(&b.Meter, &b.BucketStart, &b.Quantity, &b.EventCount); err != nil {
			return nil, err
		}
		b.BucketStart = b.BucketStart.UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}
