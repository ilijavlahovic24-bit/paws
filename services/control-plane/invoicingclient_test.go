package main

import (
	"context"
	"errors"
	"testing"
	"time"

	pb "github.com/ilijavlahovic24-bit/paws/libs/pb/paws/v1"
)

type fakeBackend struct {
	pdf       []byte
	renders   int
	renderErr error
}

func (f *fakeBackend) Get(_ context.Context, _, _ string) ([]byte, error) {
	if f.pdf == nil {
		return nil, errPDFNotFound
	}
	return f.pdf, nil
}

func (f *fakeBackend) Render(_ context.Context, _ *pb.Invoice) error {
	f.renders++
	if f.renderErr != nil {
		return f.renderErr
	}
	f.pdf = []byte("%PDF-fake")
	return nil
}

func okBuild() (*pb.Invoice, error) { return &pb.Invoice{InvoiceId: "inv_1"}, nil }

func TestFetchOrRenderExistingPDF(t *testing.T) {
	be := &fakeBackend{pdf: []byte("%PDF-existing")}
	got, err := fetchOrRender(context.Background(), be, "ten_1", "inv_1", okBuild)
	if err != nil || string(got) != "%PDF-existing" {
		t.Fatalf("got %q, %v", got, err)
	}
	if be.renders != 0 {
		t.Fatalf("an existing PDF must not be rendered again (%d renders)", be.renders)
	}
}

func TestFetchOrRenderRendersOnDemand(t *testing.T) {
	be := &fakeBackend{}
	got, err := fetchOrRender(context.Background(), be, "ten_1", "inv_1", okBuild)
	if err != nil || string(got) != "%PDF-fake" {
		t.Fatalf("got %q, %v", got, err)
	}
	if be.renders != 1 {
		t.Fatalf("renders = %d, want 1", be.renders)
	}
}

func TestFetchOrRenderPropagatesErrors(t *testing.T) {
	boom := errors.New("boom")

	be := &fakeBackend{renderErr: boom}
	if _, err := fetchOrRender(context.Background(), be, "t", "i", okBuild); !errors.Is(err, boom) {
		t.Fatalf("render error: %v", err)
	}

	be = &fakeBackend{}
	failing := func() (*pb.Invoice, error) { return nil, boom }
	if _, err := fetchOrRender(context.Background(), be, "t", "i", failing); !errors.Is(err, boom) {
		t.Fatalf("build error: %v", err)
	}
	if be.renders != 0 {
		t.Fatal("render must not run when building the request failed")
	}
}

func TestToPBInvoice(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fin := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	meter := "api_calls"

	d := InvoiceDetail{
		InvoiceSummary: InvoiceSummary{
			ID: "inv_1", PeriodStart: start, PeriodEnd: end, Currency: "USD",
			Status: "finalized", Total: 12400, FinalizedAt: &fin,
		},
		Lines: []InvoiceLineView{
			{LineNo: 1, Kind: "base_fee", Description: "Base fee", Quantity: 1, Amount: 4900},
			{LineNo: 2, Kind: "usage", Meter: &meter, Description: "Usage: api_calls", Quantity: 25000, Amount: 7500},
		},
	}
	got := toPBInvoice("ten_1", "Acme", d)

	if got.GetInvoiceId() != "inv_1" || got.GetTenantId() != "ten_1" || got.GetCustomerName() != "Acme" {
		t.Fatalf("identity fields: %+v", got)
	}
	if got.GetTotal() != 12400 || got.GetCurrency() != "USD" || got.GetStatus() != "finalized" {
		t.Fatalf("money fields: %+v", got)
	}
	if !got.GetPeriodStart().AsTime().Equal(start) || !got.GetPeriodEnd().AsTime().Equal(end) ||
		!got.GetFinalizedAt().AsTime().Equal(fin) {
		t.Fatalf("time fields: %+v", got)
	}
	if len(got.GetLines()) != 2 || got.GetLines()[0].GetMeter() != "" || got.GetLines()[1].GetMeter() != "api_calls" {
		t.Fatalf("lines: %+v", got.GetLines())
	}

	d.FinalizedAt = nil
	if toPBInvoice("ten_1", "Acme", d).GetFinalizedAt() != nil {
		t.Fatal("a draft must not get a finalized_at")
	}
}
