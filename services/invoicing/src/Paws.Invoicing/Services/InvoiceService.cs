using Paws.Invoicing.Rendering;
using Paws.Invoicing.Storage;
using Paws.V1;

namespace Paws.Invoicing.Services;

public sealed record RenderResult(string InvoiceId, string ObjectKey, long SizeBytes, bool Created);

public sealed class InvoiceNotFoundException(string message) : Exception(message);

/// <summary>
/// Business logic of the invoicing service, free of gRPC types so it can be tested directly.
/// It never calculates prices: it validates what it was given, renders it and stores the PDF.
/// </summary>
public sealed class InvoiceService(IObjectStore store)
{
    public async Task<RenderResult> RenderAsync(Invoice invoice, CancellationToken ct)
    {
        InvoiceValidator.Validate(invoice);
        var key = InvoiceKeys.Pdf(invoice.TenantId, invoice.InvoiceId);

        // Idempotent by invoice_id: if the PDF exists, do not render it again.
        if (await store.GetSizeAsync(key, ct) is { } existingSize)
            return new RenderResult(invoice.InvoiceId, key, existingSize, Created: false);

        var pdf = InvoiceRenderer.Render(invoice);
        var created = await store.PutIfAbsentAsync(key, pdf, "application/pdf", ct);
        return new RenderResult(invoice.InvoiceId, key, pdf.Length, created);
    }

    public async Task<byte[]> GetPdfAsync(string tenantId, string invoiceId, CancellationToken ct)
    {
        if (!InvoiceValidator.IsSafeId(tenantId) || !InvoiceValidator.IsSafeId(invoiceId))
            throw new InvoiceValidationException(ValidationFailure.InvalidArgument,
                "tenant_id and invoice_id must match [A-Za-z0-9_-]{1,64}");

        // The tenant is part of the key, so another tenant's invoice is simply "not found".
        return await store.GetAsync(InvoiceKeys.Pdf(tenantId, invoiceId), ct)
            ?? throw new InvoiceNotFoundException($"invoice {invoiceId} has no stored PDF");
    }
}