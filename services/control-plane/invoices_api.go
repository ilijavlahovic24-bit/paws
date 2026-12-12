package main

import (
	"log"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *server) handleUsage(w http.ResponseWriter, r *http.Request, tenantID string) {
	q := r.URL.Query()
	from, err1 := time.Parse(time.RFC3339, q.Get("from"))
	to, err2 := time.Parse(time.RFC3339, q.Get("to"))
	if err1 != nil || err2 != nil {
		http.Error(w, "from and to are required (RFC 3339), e.g. 2026-11-01T00:00:00Z", http.StatusBadRequest)
		return
	}

	points, err := s.usage.Buckets(r.Context(), tenantID, q.Get("meter"), from, to)
	if err != nil {
		if st, ok := status.FromError(err); ok {
			switch st.Code() {
			case codes.InvalidArgument:
				http.Error(w, "invalid range (from < to, at most 366 days)", http.StatusBadRequest)
				return
			case codes.Unavailable, codes.DeadlineExceeded:
				http.Error(w, "usage service unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		log.Printf("usage: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": points})
}

func (s *server) handleListInvoices(w http.ResponseWriter, r *http.Request, tenantID string) {
	list, err := s.bs.listInvoices(r.Context(), tenantID)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invoices": list})
}

func (s *server) handleGetInvoice(w http.ResponseWriter, r *http.Request, tenantID string) {
	d, err := s.bs.getInvoice(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// handleFinalizeInvoice is an admin action: billing decides when an invoice becomes final.
func (s *server) handleFinalizeInvoice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tenantID, err := s.bs.tenantOfInvoice(r.Context(), id)
	if err != nil {
		writeBillingErr(w, err)
		return
	}
	if err := s.bs.finalizeInvoice(r.Context(), tenantID, id); err != nil {
		writeBillingErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": "finalized"})
}
