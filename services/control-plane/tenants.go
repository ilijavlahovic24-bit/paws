package main

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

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
	full, prefix, hash, err := newKey(env)
	if err != nil {
		return "", err
	}
	suffix, err := randomHex(8)
	if err != nil {
		return "", err
	}
	_, err = pool.Exec(ctx,
		`INSERT INTO control.api_keys (id, tenant_id, prefix, secret_hash)
		 VALUES ($1, $2, $3, $4)`,
		"key_"+suffix, tenantID, prefix, hash)
	if err != nil {
		return "", err
	}
	return full, nil
}

func verifyKey(ctx context.Context, pool *pgxpool.Pool, key string) (string, error) {
	prefix, secret, err := parseKey(key)
	if err != nil {
		return "", err
	}
	var tenantID string
	var hash []byte
	err = pool.QueryRow(ctx,
		`SELECT tenant_id, secret_hash FROM control.api_keys
		 WHERE prefix = $1 AND revoked_at IS NULL`, prefix).Scan(&tenantID, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errInvalidKey
	}
	if err != nil {
		return "", err
	}
	if !secretMatches(secret, hash) {
		return "", errInvalidKey
	}
	return tenantID, nil
}
