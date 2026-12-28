package main

import (
	"errors"
	"log"
	"net/http"
)

// keyAuth authenticates a request by API key and hands the tenant and key id to the handler.
// The key lives in the "control" schema; the tenant is not known until the key is verified
// (the bootstrap problem), so verification uses the owner connection.
func (s *server) keyAuth(next func(http.ResponseWriter, *http.Request, authInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := bearer(r)
		if key == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		info, err := verifyKeyInfo(r.Context(), s.pool, key)
		if errors.Is(err, errInvalidKey) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if err != nil {
			log.Printf("verifyKey: %v", err)
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		next(w, r, info)
	}
}

// tenant is keyAuth for handlers that only need the tenant id.
func (s *server) tenant(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return s.keyAuth(func(w http.ResponseWriter, r *http.Request, a authInfo) {
		next(w, r, a.TenantID)
	})
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request, a authInfo) {
	name, err := s.bs.tenantName(r.Context(), a.TenantID)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"tenant_id":   a.TenantID,
		"tenant_name": name,
		"key_id":      a.KeyID,
	})
}

func (s *server) handleListKeys(w http.ResponseWriter, r *http.Request, a authInfo) {
	keys, err := s.bs.listKeys(r.Context(), a.TenantID, a.KeyID)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (s *server) handleRotateKey(w http.ResponseWriter, r *http.Request, a authInfo) {
	var in struct {
		RevokeOld *bool `json:"revoke_old"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &in) { // the body is optional
		return
	}
	revokeOld := in.RevokeOld == nil || *in.RevokeOld // default: revoke the old key

	res, err := s.bs.rotateKey(r.Context(), a, s.env, revokeOld)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store") // the response contains a secret
	writeJSON(w, http.StatusCreated, res)
}

func (s *server) handleRevokeKey(w http.ResponseWriter, r *http.Request, a authInfo) {
	if err := s.bs.revokeKey(r.Context(), a.TenantID, r.PathValue("id")); err != nil {
		writeBillingErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
