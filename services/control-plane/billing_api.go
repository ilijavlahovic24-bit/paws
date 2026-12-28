package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"
)

/*
// tenant authenticates a request by API key and passes the tenant ID to the handler.
// The key lives in the "control" schema, which has no RLS: the tenant is not known
// until the key is verified (the bootstrap problem), so this uses the owner pool.

	func (s *server) tenant(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			key := bearer(r)
			if key == "" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			tenantID, err := verifyKey(r.Context(), s.pool, key)
			if errors.Is(err, errInvalidKey) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if err != nil {
				log.Printf("verifyKey: %v", err)
				http.Error(w, "service unavailable", http.StatusServiceUnavailable)
				return
			}
			next(w, r, tenantID)
		}
	}
*/
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return false
	}
	return true
}

func writeBillingErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errBadRequest):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, errLastKey):
		http.Error(w, "cannot revoke the last active key; rotate it instead", http.StatusConflict)
	case errors.Is(err, errConflict):
		http.Error(w, "already exists", http.StatusConflict)
	case errors.Is(err, errKeyRevoked):
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	case errors.Is(err, errNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		log.Printf("billing: %v", err) // details go to the log, never to the caller
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

func (s *server) handleCreateMeter(w http.ResponseWriter, r *http.Request, tenantID string) {
	var in struct {
		Name        string `json:"name"`
		Unit        string `json:"unit"`
		Aggregation string `json:"aggregation"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	id, err := s.bs.createMeter(r.Context(), tenantID, in.Name, in.Unit, in.Aggregation)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *server) handleCreatePlan(w http.ResponseWriter, r *http.Request, tenantID string) {
	var in PlanInput
	if !decodeJSON(w, r, &in) {
		return
	}
	id, err := s.bs.createPlan(r.Context(), tenantID, in)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *server) handleCreateSubscription(w http.ResponseWriter, r *http.Request, tenantID string) {
	var in struct {
		PlanID string `json:"plan_id"`
		Period string `json:"period"`
		Start  string `json:"start"` // YYYY-MM-DD, first day of a month
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	start, err := time.Parse("2006-01-02", in.Start)
	if err != nil {
		http.Error(w, "start must be a date like 2026-12-01", http.StatusBadRequest)
		return
	}
	id, err := s.bs.createSubscription(r.Context(), tenantID, in.PlanID, in.Period, start)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *server) handleBillingRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PeriodEnd string `json:"period_end"` // YYYY-MM-DD, first day of a month
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	periodEnd, err := time.Parse("2006-01-02", in.PeriodEnd)
	if err != nil || periodEnd.Day() != 1 {
		http.Error(w, "period_end must be the first day of a month, e.g. 2026-12-01", http.StatusBadRequest)
		return
	}
	if periodEnd.After(time.Now().UTC()) {
		http.Error(w, "period_end must not be in the future", http.StatusBadRequest)
		return
	}
	res, err := s.runner.run(r.Context(), periodEnd)
	if err != nil {
		log.Printf("billing run: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
