using Google.Protobuf;
using Grpc.Core;
using Paws.Invoicing.Rendering;
using Paws.V1;

namespace Paws.Invoicing.Services;

// Implements the InvoicingService contract generated from proto/paws/v1/invoicing.proto.
public class InvoicingGrpcService(InvoiceService invoices, ILogger<InvoicingGrpcService> log)
    : InvoicingService.InvoicingServiceBase
{
    public override Task<RenderInvoiceResponse> RenderInvoice(RenderInvoiceRequest request, ServerCallContext context)
        => Guard(async () =>
        {
            if (request.Invoice is null)
                throw new InvoiceValidationException(ValidationFailure.InvalidArgument, "invoice is required");

            var r = await invoices.RenderAsync(request.Invoice, context.CancellationToken);
            return new RenderInvoiceResponse
            {
                InvoiceId = r.InvoiceId,
                ObjectKey = r.ObjectKey,
                SizeBytes = r.SizeBytes,
                Created = r.Created,
            };
        });

    public override Task<GetInvoicePdfResponse> GetInvoicePdf(GetInvoicePdfRequest request, ServerCallContext context)
        => Guard(async () =>
        {
            var pdf = await invoices.GetPdfAsync(request.TenantId, request.InvoiceId, context.CancellationToken);
            return new GetInvoicePdfResponse { Pdf = ByteString.CopyFrom(pdf) };
        });

    // Expected failures become proper gRPC statuses; anything else is a bug and propagates.
    private async Task<T> Guard<T>(Func<Task<T>> work)
    {
        try
        {
            return await work();
        }
        catch (Exception e) when (GrpcErrors.ToRpc(e) is { } rpc)
        {
            log.LogWarning(e, "request failed with {Code}", rpc.StatusCode);
            throw rpc;
        }
    }
}