package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

const (
	maxBodyBytes = 1 << 20 // 1 MiB
	maxBatch     = 1000
)

type api struct {
	auth    *authenticator
	limiter *rateLimiter
	val     *validator
	pub     publisher
}

func (a *api) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v1/events", a.handleEvents)
	return mux
}

type rejection struct {
	EventID string `json:"event_id"`
	Reason  string `json:"reason"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (a *api) handleEvents(w http.ResponseWriter, r *http.Request) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	tenantID, err := a.auth.authenticate(r.Context(), strings.TrimPrefix(h, "Bearer "))
	if errors.Is(err, errUnauthorized) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "auth servis nedostupan", http.StatusServiceUnavailable)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var in struct {
		Events []UsageEvent `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "telo je veće od 1 MiB", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "loš JSON", http.StatusBadRequest)
		return
	}
	if len(in.Events) == 0 || len(in.Events) > maxBatch {
		http.Error(w, "batch mora imati 1 do 1000 događaja", http.StatusBadRequest)
		return
	}

	if !a.limiter.allow(tenantID, float64(len(in.Events))) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}

	valid := make([]UsageEvent, 0, len(in.Events))
	rejected := []rejection{}
	for _, e := range in.Events {
		if reason := a.val.validate(e); reason != "" {
			rejected = append(rejected, rejection{EventID: e.EventID, Reason: reason})
			continue
		}
		valid = append(valid, e)
	}

	if len(valid) > 0 {
		if err := a.pub.publish(r.Context(), tenantID, valid); err != nil {
			http.Error(w, "upis nije uspeo, pokušaj ponovo", http.StatusServiceUnavailable)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accepted": len(valid), "rejected": rejected})
}
