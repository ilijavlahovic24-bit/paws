using Google.Protobuf.WellKnownTypes;
using Paws.V1;

namespace Paws.Invoicing.Rendering;

public static class SampleInvoice
{
    private static Timestamp Utc(int y, int m, int d, int h = 0, int min = 0) =>
        Timestamp.FromDateTime(new DateTime(y, m, d, h, min, 0, DateTimeKind.Utc));

    public static Invoice Create()
    {
        var inv = new Invoice
        {
            InvoiceId = "inv_sample0001",
            TenantId = "ten_sample",
            CustomerName = "Acme Šabac d.o.o.", 
            PeriodStart = Utc(2026, 11, 1),
            PeriodEnd = Utc(2026, 12, 1),
            Currency = "USD",
            Status = "finalized",
            FinalizedAt = Utc(2026, 12, 2, 9, 30),
        };
        inv.Lines.Add(new InvoiceLine { LineNo = 1, Kind = "base_fee", Description = "Base fee", Quantity = 1, Amount = 4900 });
        inv.Lines.Add(new InvoiceLine { LineNo = 2, Kind = "usage", Meter = "api_calls", Description = "Usage: api_calls", Quantity = 25000, Amount = 7500 });
        inv.Lines.Add(new InvoiceLine { LineNo = 3, Kind = "correction", Meter = "api_calls", Description = "Correction 2026-10: api_calls (+5000 units)", Quantity = 5000, Amount = 1000 });
        inv.Total = inv.Lines.Sum(l => l.Amount); // 13400
        return inv;
    }
}