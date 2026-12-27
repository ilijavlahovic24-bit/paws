package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"time"

	pb "github.com/ilijavlahovic24-bit/paws/libs/pb/paws/v1"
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

// renderPDF asks the invoicing service to render and store the PDF. Idempotent on the other side.
func (s *server) renderPDF(ctx context.Context, tenantID, invoiceID string) error {
	d, err := s.bs.getInvoice(ctx, tenantID, invoiceID)
	if err != nil {
		return err
	}
	name, err := s.bs.tenantName(ctx, tenantID)
	if err != nil {
		return err
	}
	return s.pdf.Render(ctx, toPBInvoice(tenantID, name, d))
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

	// The invoice is final now and the PDF is only a derived artifact. If the invoicing
	// service is down, finalization must not fail: GET /v1/invoices/{id}/pdf renders on demand.
	pdfState := "ready"
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.renderPDF(ctx, tenantID, id); err != nil {
		log.Printf("render pdf for %s: %v", id, err)
		pdfState = "pending"
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": "finalized", "pdf": pdfState})
}

func (s *server) handleInvoicePDF(w http.ResponseWriter, r *http.Request, tenantID string) {
	id := r.PathValue("id")
	d, err := s.bs.getInvoice(r.Context(), tenantID, id)
	if err != nil {
		writeBillingErr(w, err) // 404 for a missing invoice and for another tenant's invoice
		return
	}
	if d.Status != "finalized" {
		http.Error(w, "invoice is not finalized yet", http.StatusConflict)
		return
	}

	pdf, err := fetchOrRender(r.Context(), s.pdf, tenantID, id, func() (*pb.Invoice, error) {
		name, err := s.bs.tenantName(r.Context(), tenantID)
		if err != nil {
			return nil, err
		}
		return toPBInvoice(tenantID, name, d), nil
	})
	if err != nil {
		writePDFErr(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+id+`.pdf"`)
	w.Header().Set("Cache-Control", "private, max-age=3600") // a finalized invoice never changes
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

func writePDFErr(w http.ResponseWriter, err error) {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded:
		http.Error(w, "pdf service unavailable, try again", http.StatusServiceUnavailable)
	default:
		log.Printf("pdf: %v", err) // details go to the log, never to the caller
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
