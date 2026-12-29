package main

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// execer is satisfied by both *pgxpool.Pool and pgx.Tx, so a key can be created either
// directly (admin) or inside a tenant transaction (rotation under RLS).
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func createTenant(ctx context.Context, pool *pgxpool.Pool, name string) (string, error) {
	suffix, err := randomHex(8)
	if err != nil {
		return "", err
	}
	id := "ten_" + suffix
	_, err = pool.Exec(ctx,
		`INSERT INTO control.tenants (id, name) VALUES ($1, $2)`, id, name)
	return id, err
}

func createKey(ctx context.Context, pool *pgxpool.Pool, tenantID, env string) (string, error) {
	_, full, err := insertKey(ctx, pool, tenantID, env)
	return full, err
}

// verifyKeyInfo returns the tenant and the id of the key if it is valid and not revoked.
func verifyKeyInfo(ctx context.Context, pool *pgxpool.Pool, key string) (authInfo, error) {
	var info authInfo
	prefix, secret, err := parseKey(key)
	if err != nil {
		return info, errInvalidKey // malformed key is a client error
	}
	var hash []byte
	err = pool.QueryRow(ctx,
		`SELECT id, tenant_id, secret_hash FROM control.api_keys
		 WHERE prefix = $1 AND revoked_at IS NULL`, prefix).Scan(&info.KeyID, &info.TenantID, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return info, errInvalidKey
	}
	if err != nil {
		return info, err
	}
	if !secretMatches(secret, hash) {
		return info, errInvalidKey
	}
	return info, nil
}

// verifyKey returns only the tenant (used by /internal/verify and the tenant middleware).
func verifyKey(ctx context.Context, pool *pgxpool.Pool, key string) (string, error) {
	info, err := verifyKeyInfo(ctx, pool, key)
	return info.TenantID, err
}

// insertKey creates a key and returns its id and the full key. The full key exists only in
// this return value: it is not stored anywhere, so it can be shown to the user exactly once.
func insertKey(ctx context.Context, db execer, tenantID, env string) (id, full string, err error) {
	full, prefix, hash, err := newKey(env)
	if err != nil {
		return "", "", err
	}
	suffix, err := randomHex(8)
	if err != nil {
		return "", "", err
	}
	id = "key_" + suffix
	_, err = db.Exec(ctx,
		`INSERT INTO control.api_keys (id, tenant_id, prefix, secret_hash) VALUES ($1, $2, $3, $4)`,
		id, tenantID, prefix, hash)
	if err != nil {
		return "", "", err
	}
	return id, full, nil
}
