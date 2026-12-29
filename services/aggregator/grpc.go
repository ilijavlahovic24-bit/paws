package main

import (
	"context"
	"errors"
	"log/slog"

	pb "github.com/ilijavlahovic24-bit/paws/libs/pb/paws/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// queryServer implements UsageQueryService on top of store.getUsage.
type queryServer struct {
	pb.UnimplementedUsageQueryServiceServer
	store *store
}

func (q *queryServer) GetUsage(ctx context.Context, req *pb.GetUsageRequest) (*pb.GetUsageResponse, error) {
	if req.GetFrom() == nil || req.GetTo() == nil {
		return nil, status.Error(codes.InvalidArgument, "from and to are required")
	}

	buckets, err := q.store.getUsage(ctx, req.GetTenantId(), req.GetMeter(),
		req.GetFrom().AsTime(), req.GetTo().AsTime())
	if errors.Is(err, errInvalidQuery) {
		return nil, status.Error(codes.InvalidArgument, "invalid query: tenant_id required, from < to, range <= 366 days")
	}
	if err != nil {
		// Details go to the log, never to the caller.
		slog.ErrorContext(ctx, "GetUsage failed", "error", err)
		return nil, status.Error(codes.Internal, "internal error")
	}

	resp := &pb.GetUsageResponse{Buckets: make([]*pb.UsageBucket, 0, len(buckets))}
	for _, b := range buckets {
		resp.Buckets = append(resp.Buckets, &pb.UsageBucket{
			Meter:       b.Meter,
			BucketStart: timestamppb.New(b.BucketStart),
			Quantity:    b.Quantity,
			EventCount:  b.EventCount,
		})
	}
	return resp, nil
}
