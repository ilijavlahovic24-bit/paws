package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type server struct {
	pool     *pgxpool.Pool // owner connection: control schema, migrations
	adminKey string
	env      string
	bs       *billingStore
	runner   *billingRunner
	usage    usageQuerier
	pdf      pdfBackend
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /admin/tenants", s.admin(s.handleCreateTenant))
	mux.HandleFunc("POST /admin/tenants/{id}/keys", s.admin(s.handleCreateKey))
	mux.HandleFunc("POST /internal/verify", s.admin(s.handleVerify))

	mux.HandleFunc("POST /v1/meters", s.tenant(s.handleCreateMeter))
	mux.HandleFunc("POST /v1/plans", s.tenant(s.handleCreatePlan))
	mux.HandleFunc("POST /v1/subscriptions", s.tenant(s.handleCreateSubscription))
	mux.HandleFunc("POST /admin/billing/run", s.admin(s.handleBillingRun))

	mux.HandleFunc("GET /v1/usage", s.tenant(s.handleUsage))
	mux.HandleFunc("GET /v1/invoices", s.tenant(s.handleListInvoices))
	mux.HandleFunc("GET /v1/invoices/{id}", s.tenant(s.handleGetInvoice))
	mux.HandleFunc("POST /admin/invoices/{id}/finalize", s.admin(s.handleFinalizeInvoice))

	mux.HandleFunc("GET /v1/invoices/{id}/pdf", s.tenant(s.handleInvoicePDF))

	mux.HandleFunc("GET /v1/me", s.keyAuth(s.handleMe))
	mux.HandleFunc("GET /v1/keys", s.keyAuth(s.handleListKeys))
	mux.HandleFunc("POST /v1/keys/rotate", s.keyAuth(s.handleRotateKey))
	mux.HandleFunc("DELETE /v1/keys/{id}", s.keyAuth(s.handleRevokeKey))

	return mux
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(h, "Bearer ")
}

func (s *server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(s.adminKey)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *server) handleCreateTenant(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	id, err := createTenant(r.Context(), s.pool, in.Name)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"tenant_id": id})
}

func (s *server) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	key, err := createKey(r.Context(), s.pool, r.PathValue("id"), s.env)
	if err != nil {
		http.Error(w, "error (tenant does not exist?)", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"key": key})
}

func (s *server) handleVerify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "loš zahtev", http.StatusBadRequest)
		return
	}
	tid, err := verifyKey(r.Context(), s.pool, in.Key)
	if errors.Is(err, errInvalidKey) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_key"})
		return
	}
	if err != nil {
		// System failure, not a bad key: it must show up as 5xx
		slog.ErrorContext(r.Context(), "key verification unavailable", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"tenant_id": tid})
}
