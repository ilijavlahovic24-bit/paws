using Grpc.Core;
using Paws.V1;

namespace Paws.Invoicing.Services;

// Implements the InvoicingService contract generated from proto/paws/v1/invoicing.proto.
public class InvoicingGrpcService : InvoicingService.InvoicingServiceBase
{
    public override Task<RenderInvoiceResponse> RenderInvoice(RenderInvoiceRequest request, ServerCallContext context)
        => throw new RpcException(new Status(StatusCode.Unimplemented, "RenderInvoice is not implemented yet"));

    public override Task<GetInvoicePdfResponse> GetInvoicePdf(GetInvoicePdfRequest request, ServerCallContext context)
        => throw new RpcException(new Status(StatusCode.Unimplemented, "GetInvoicePdf is not implemented yet"));
}