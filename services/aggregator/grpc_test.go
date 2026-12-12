package main

import (
	"context"
	"net"
	"testing"
	"time"

	pb "github.com/ilijavlahovic24-bit/paws/libs/pb/paws/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestGetUsageGRPC(t *testing.T) {
	s, tenant := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	ts := func(h int) time.Time { return time.Date(2026, 12, 10, h, 15, 0, 0, time.UTC) }

	_, err := s.applyBatch(ctx, []Event{
		{TenantID: tenant, EventID: "g1", Meter: "api_calls", Quantity: 4, EventTime: ts(11), ReceivedAt: now},
		{TenantID: tenant, EventID: "g2", Meter: "api_calls", Quantity: 6, EventTime: ts(11), ReceivedAt: now},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Real server on a random free port.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := grpc.NewServer()
	pb.RegisterUsageQueryServiceServer(gs, &queryServer{store: s})
	go gs.Serve(lis)
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := pb.NewUsageQueryServiceClient(conn)

	resp, err := client.GetUsage(ctx, &pb.GetUsageRequest{
		TenantId: tenant,
		From:     timestamppb.New(ts(0)),
		To:       timestamppb.New(ts(23)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Buckets) != 1 || resp.Buckets[0].Quantity != 10 || resp.Buckets[0].EventCount != 2 {
		t.Fatalf("unexpected response: %v", resp)
	}
	if got := resp.Buckets[0].BucketStart.AsTime(); !got.Equal(time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("bucket_start = %v", got)
	}

	// Missing from/to must be a client error, not an internal one.
	_, err = client.GetUsage(ctx, &pb.GetUsageRequest{TenantId: tenant})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}
}
