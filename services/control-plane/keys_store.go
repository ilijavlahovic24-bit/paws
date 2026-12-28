package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// authInfo is what a verified API key tells us.
type authInfo struct {
	TenantID string
	KeyID    string
}

type KeyView struct {
	ID        string     `json:"id"`
	Prefix    string     `json:"prefix"`
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	Current   bool       `json:"current"`
}

type RotateResult struct {
	ID           string `json:"id"`
	Key          string `json:"key"`
	RevokedKeyID string `json:"revoked_key_id,omitempty"`
}

var (
	errLastKey    = fmt.Errorf("%w: cannot revoke the last active key", errConflict)
	errKeyRevoked = errors.New("key is revoked")
)

func (b *billingStore) listKeys(ctx context.Context, tenantID, currentKeyID string) ([]KeyView, error) {
	out := []KeyView{}
	err := b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id, prefix, created_at, revoked_at FROM control.api_keys
			  WHERE tenant_id = $1 ORDER BY created_at DESC, id`, tenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k KeyView
			if err := rows.Scan(&k.ID, &k.Prefix, &k.CreatedAt, &k.RevokedAt); err != nil {
				return err
			}
			k.CreatedAt, k.RevokedAt = k.CreatedAt.UTC(), utcPtr(k.RevokedAt)
			k.Current = k.ID == currentKeyID
			out = append(out, k)
		}
		return rows.Err()
	})
	return out, err
}

// rotateKey creates a new key for the tenant. With revokeOld the key used for the call is
// revoked in the same transaction, so there is never a moment with two live copies by accident.
func (b *billingStore) rotateKey(ctx context.Context, a authInfo, env string, revokeOld bool) (RotateResult, error) {
	var res RotateResult
	err := b.inTenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
		// Lock the key being used. If a concurrent rotation already revoked it,
		// this call must not create a second new key.
		var revoked *time.Time
		err := tx.QueryRow(ctx,
			`SELECT revoked_at FROM control.api_keys WHERE id = $1 AND tenant_id = $2 FOR UPDATE`,
			a.KeyID, a.TenantID).Scan(&revoked)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if revoked != nil {
			return errKeyRevoked
		}

		id, full, err := insertKey(ctx, tx, a.TenantID, env)
		if err != nil {
			return err
		}
		res = RotateResult{ID: id, Key: full}

		if revokeOld {
			if _, err := tx.Exec(ctx,
				`UPDATE control.api_keys SET revoked_at = now() WHERE id = $1 AND tenant_id = $2`,
				a.KeyID, a.TenantID); err != nil {
				return err
			}
			res.RevokedKeyID = a.KeyID
		}
		return nil
	})
	return res, err
}

// revokeKey is idempotent and refuses to revoke the last active key of a tenant.
func (b *billingStore) revokeKey(ctx context.Context, tenantID, keyID string) error {
	return b.inTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		// Lock every active key of the tenant (sorted: the same order everywhere, so no deadlocks).
		// This serializes revocations: two concurrent calls cannot leave the tenant with zero keys.
		rows, err := tx.Query(ctx,
			`SELECT id FROM control.api_keys
			  WHERE tenant_id = $1 AND revoked_at IS NULL ORDER BY id FOR UPDATE`, tenantID)
		if err != nil {
			return err
		}
		var active []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			active = append(active, id)
		}
		rows.Close() // must be closed before the next query on the same transaction
		if err := rows.Err(); err != nil {
			return err
		}

		if !slices.Contains(active, keyID) {
			var exists bool
			if err := tx.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM control.api_keys WHERE id = $1 AND tenant_id = $2)`,
				keyID, tenantID).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return nil // already revoked: DELETE is idempotent
			}
			return errNotFound
		}
		if len(active) == 1 {
			return errLastKey
		}
		_, err = tx.Exec(ctx,
			`UPDATE control.api_keys SET revoked_at = now() WHERE id = $1 AND tenant_id = $2`,
			keyID, tenantID)
		return err
	})
}
