using System.Globalization;
using Google.Protobuf.WellKnownTypes;
using Paws.V1;
using QuestPDF.Fluent;
using QuestPDF.Helpers;
using QuestPDF.Infrastructure;

namespace Paws.Invoicing.Rendering;

public static class InvoiceRenderer
{
    public static byte[] Render(Invoice invoice) => new InvoiceDocument(invoice).GeneratePdf();
}

/// <summary>Layout of one invoice. Prints exactly what it is given; no calculations except formatting.</summary>
public class InvoiceDocument : IDocument
{
    private readonly Invoice _inv;

    public InvoiceDocument(Invoice inv) => _inv = inv;

    // Metadata comes from the invoice (not from the clock), so the same input gives the same metadata.
    public DocumentMetadata GetMetadata() => new()
    {
        Title = $"Invoice {_inv.InvoiceId}",
        Author = "Paws",
        CreationDate = _inv.FinalizedAt.ToDateTimeOffset(),
        ModifiedDate = _inv.FinalizedAt.ToDateTimeOffset(),
    };

    public void Compose(IDocumentContainer container)
    {
        container.Page(page =>
        {
            page.Size(PageSizes.A4);
            page.Margin(40);
            page.DefaultTextStyle(x => x.FontSize(10));

            page.Header().Element(ComposeHeader);
            page.Content().PaddingVertical(20).Element(ComposeContent);
            page.Footer().AlignCenter().Text(t =>
            {
                t.Span("Page ");
                t.CurrentPageNumber();
                t.Span(" of ");
                t.TotalPages();
            });
        });
    }

    private void ComposeHeader(IContainer c)
    {
        c.Row(row =>
        {
            row.RelativeItem().Column(col =>
            {
                col.Item().Text("INVOICE").FontSize(24).SemiBold();
                col.Item().Text(_inv.InvoiceId).FontColor(Colors.Grey.Darken1);
            });
            row.ConstantItem(200).Column(col =>
            {
                col.Item().AlignRight().Text("Paws").FontSize(14).SemiBold();
                col.Item().AlignRight().Text($"Issued: {Date(_inv.FinalizedAt)}");
            });
        });
    }

    private void ComposeContent(IContainer c)
    {
        c.Column(col =>
        {
            col.Spacing(16);

            col.Item().Row(row =>
            {
                row.RelativeItem().Column(b =>
                {
                    b.Item().Text("Billed to").SemiBold();
                    b.Item().Text(_inv.CustomerName);
                    b.Item().Text($"Account: {_inv.TenantId}").FontColor(Colors.Grey.Darken1);
                });
                row.RelativeItem().Column(b =>
                {
                    b.Item().Text("Billing period").SemiBold();
                    // The period is [start, end): show the last included day, not the exclusive end.
                    b.Item().Text($"{Date(_inv.PeriodStart)} to {Date(Timestamp.FromDateTime(_inv.PeriodEnd.ToDateTime().AddTicks(-1)))}");
                });
            });

            col.Item().Element(ComposeTable);

            col.Item().AlignRight().Text($"Total: {Money.Format(_inv.Total, _inv.Currency)}").FontSize(14).SemiBold();
        });
    }

    private void ComposeTable(IContainer c)
    {
        if (_inv.Lines.Count == 0)
        {
            c.Text("No charges in this period.").FontColor(Colors.Grey.Darken1);
            return;
        }

        c.Table(table =>
        {
            table.ColumnsDefinition(cols =>
            {
                cols.ConstantColumn(28);
                cols.RelativeColumn();
                cols.ConstantColumn(70);
                cols.ConstantColumn(100);
            });

            table.Header(h =>
            {
                h.Cell().Element(HeaderCell).Text("#");
                h.Cell().Element(HeaderCell).Text("Description");
                h.Cell().Element(HeaderCell).AlignRight().Text("Qty");
                h.Cell().Element(HeaderCell).AlignRight().Text("Amount");
            });

            foreach (var l in _inv.Lines.OrderBy(x => x.LineNo))
            {
                var qty = l.Kind == "correction"
                    ? l.Quantity.ToString("+#,##0;-#,##0;0", CultureInfo.InvariantCulture)
                    : l.Quantity.ToString("N0", CultureInfo.InvariantCulture);

                table.Cell().Element(BodyCell).Text(l.LineNo.ToString(CultureInfo.InvariantCulture));
                table.Cell().Element(BodyCell).Text(l.Description);
                table.Cell().Element(BodyCell).AlignRight().Text(qty);
                table.Cell().Element(BodyCell).AlignRight().Text(Money.Format(l.Amount, _inv.Currency));
            }
        });
    }

    private static IContainer HeaderCell(IContainer c) =>
        c.DefaultTextStyle(x => x.SemiBold()).PaddingVertical(5).BorderBottom(1).BorderColor(Colors.Black);

    private static IContainer BodyCell(IContainer c) =>
        c.BorderBottom(1).BorderColor(Colors.Grey.Lighten2).PaddingVertical(5);

    private static string Date(Timestamp ts) =>
        ts.ToDateTime().ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);
}