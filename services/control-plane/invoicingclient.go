package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	pb "github.com/ilijavlahovic24-bit/paws/libs/pb/paws/v1"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var errPDFNotFound = errors.New("invoice pdf not found")

// pdfBackend is what control-plane needs from the invoicing service.
// It is an interface so tests can replace the network call with a fake.
type pdfBackend interface {
	Render(ctx context.Context, inv *pb.Invoice) error
	Get(ctx context.Context, tenantID, invoiceID string) ([]byte, error)
}

type grpcInvoicingClient struct {
	conn   *grpc.ClientConn
	client pb.InvoicingServiceClient
}

func newGRPCInvoicingClient(addr string) (*grpcInvoicingClient, error) {
	// Plain text is fine on localhost; production needs TLS/mTLS between services.
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		// Client spans and trace context in gRPC metadata
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
	)
	if err != nil {
		return nil, err
	}
	return &grpcInvoicingClient{conn: conn, client: pb.NewInvoicingServiceClient(conn)}, nil
}

func (c *grpcInvoicingClient) close() { c.conn.Close() }

// Render is idempotent on the server side: calling it again for the same invoice is safe.
func (c *grpcInvoicingClient) Render(ctx context.Context, inv *pb.Invoice) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := c.client.RenderInvoice(ctx, &pb.RenderInvoiceRequest{Invoice: inv}); err != nil {
		return fmt.Errorf("invoicing RenderInvoice: %w", err)
	}
	return nil
}

func (c *grpcInvoicingClient) Get(ctx context.Context, tenantID, invoiceID string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := c.client.GetInvoicePdf(ctx, &pb.GetInvoicePdfRequest{TenantId: tenantID, InvoiceId: invoiceID})
	if status.Code(err) == codes.NotFound {
		return nil, errPDFNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("invoicing GetInvoicePdf: %w", err)
	}
	return resp.GetPdf(), nil
}

// toPBInvoice maps an invoice read from the database to the invoicing contract.
func toPBInvoice(tenantID, customerName string, d InvoiceDetail) *pb.Invoice {
	inv := &pb.Invoice{
		InvoiceId:    d.ID,
		TenantId:     tenantID,
		CustomerName: customerName,
		PeriodStart:  timestamppb.New(d.PeriodStart),
		PeriodEnd:    timestamppb.New(d.PeriodEnd),
		Currency:     d.Currency,
		Status:       d.Status,
		Total:        d.Total,
	}
	if d.FinalizedAt != nil {
		inv.FinalizedAt = timestamppb.New(*d.FinalizedAt)
	}
	for _, l := range d.Lines {
		line := &pb.InvoiceLine{
			LineNo:      int32(l.LineNo),
			Kind:        l.Kind,
			Description: l.Description,
			Quantity:    l.Quantity,
			Amount:      l.Amount,
		}
		if l.Meter != nil {
			line.Meter = *l.Meter
		}
		inv.Lines = append(inv.Lines, line)
	}
	return inv
}

// fetchOrRender returns the stored PDF; if it does not exist yet (invoicing was down at
// finalization time), it renders it on demand and fetches it again. Safe to repeat.
func fetchOrRender(ctx context.Context, be pdfBackend, tenantID, invoiceID string,
	build func() (*pb.Invoice, error)) ([]byte, error) {

	pdf, err := be.Get(ctx, tenantID, invoiceID)
	if err == nil {
		return pdf, nil
	}
	if !errors.Is(err, errPDFNotFound) {
		return nil, err
	}
	inv, err := build()
	if err != nil {
		return nil, err
	}
	if err := be.Render(ctx, inv); err != nil {
		return nil, err
	}
	return be.Get(ctx, tenantID, invoiceID)
}
