using Amazon.Runtime;
using Grpc.Core;
using Paws.Invoicing.Rendering;

namespace Paws.Invoicing.Services;

public static class GrpcErrors
{
    /// <summary>Maps a domain/infrastructure exception to a gRPC status, or null if it is not an expected one.</summary>
    public static RpcException? ToRpc(Exception e) => e switch
    {
        InvoiceValidationException v when v.Failure == ValidationFailure.FailedPrecondition
            => new RpcException(new Status(StatusCode.FailedPrecondition, v.Message)),
        InvoiceValidationException v
            => new RpcException(new Status(StatusCode.InvalidArgument, v.Message)),
        InvoiceNotFoundException n
            => new RpcException(new Status(StatusCode.NotFound, n.Message)),
        // The caller may retry later; the internal cause goes to the log, not to the caller.
        AmazonServiceException or HttpRequestException
            => new RpcException(new Status(StatusCode.Unavailable, "object store unavailable")),
        _ => null,
    };
}