package main

import (
	"context"
	"fmt"
	"time"

	pb "github.com/ilijavlahovic24-bit/paws/libs/pb/paws/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// usageSource is what the billing run needs from the aggregator.
// It is an interface so tests can replace the network call with a fake.
type usageSource interface {
	UsageByMeter(ctx context.Context, tenantID string, from, to time.Time) (map[string]int64, error)
}

type grpcUsageClient struct {
	conn   *grpc.ClientConn
	client pb.UsageQueryServiceClient
}

func newGRPCUsageClient(addr string) (*grpcUsageClient, error) {
	// Plain text is fine on localhost; production needs TLS/mTLS between services.
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &grpcUsageClient{conn: conn, client: pb.NewUsageQueryServiceClient(conn)}, nil
}

func (c *grpcUsageClient) close() { c.conn.Close() }

// UsageByMeter returns the total usage per meter in [from, to), summing hourly buckets.
func (c *grpcUsageClient) UsageByMeter(ctx context.Context, tenantID string, from, to time.Time) (map[string]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	resp, err := c.client.GetUsage(ctx, &pb.GetUsageRequest{
		TenantId: tenantID,
		From:     timestamppb.New(from),
		To:       timestamppb.New(to),
	})
	if err != nil {
		return nil, fmt.Errorf("aggregator GetUsage: %w", err)
	}
	out := make(map[string]int64)
	for _, b := range resp.Buckets {
		sum, err := addCheck(out[b.Meter], b.Quantity)
		if err != nil {
			return nil, err
		}
		out[b.Meter] = sum
	}
	return out, nil
}
