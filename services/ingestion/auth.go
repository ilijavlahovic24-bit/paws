package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

var errUnauthorized = errors.New("nevažeći API ključ")

type cacheEntry struct {
	tenantID string
	expires  time.Time
}

type authenticator struct {
	verifyURL string
	adminKey  string
	client    *http.Client
	ttl       time.Duration
	now       func() time.Time

	mu    sync.Mutex
	cache map[string]cacheEntry
}

func newAuthenticator(verifyURL, adminKey string) *authenticator {
	return &authenticator{
		verifyURL: verifyURL,
		adminKey:  adminKey,
		client: &http.Client{
			Timeout: 3 * time.Second,
			// Adds a client span and sends the traceparent header to control-plane
			Transport: otelhttp.NewTransport(http.DefaultTransport),
		},
		ttl:   30 * time.Second,
		now:   time.Now,
		cache: make(map[string]cacheEntry),
	}
}

// authenticate returns the tenant ID. errUnauthorized means 401, any other error means 503.
func (a *authenticator) authenticate(ctx context.Context, key string) (string, error) {
	sum := sha256.Sum256([]byte(key))
	ck := hex.EncodeToString(sum[:]) // the raw key is never cached

	a.mu.Lock()
	if e, ok := a.cache[ck]; ok && a.now().Before(e.expires) {
		a.mu.Unlock()
		return e.tenantID, nil
	}
	a.mu.Unlock()

	body, _ := json.Marshal(map[string]string{"key": key})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.verifyURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+a.adminKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("control-plane nedostupan: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		var out struct {
			TenantID string `json:"tenant_id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.TenantID == "" {
			return "", errors.New("loš odgovor control-plane-a")
		}
		a.mu.Lock()
		a.cache[ck] = cacheEntry{tenantID: out.TenantID, expires: a.now().Add(a.ttl)}
		a.mu.Unlock()
		return out.TenantID, nil
	case http.StatusUnauthorized:
		return "", errUnauthorized
	default:
		return "", fmt.Errorf("control-plane vratio %d", resp.StatusCode)
	}
}
