using System.Text;
using Paws.Invoicing.Rendering;
using Paws.V1;

namespace Paws.Invoicing.Tests;

public class MoneyTests
{
    [Theory]
    [InlineData(13400, "USD", "USD 134.00")]
    [InlineData(0, "USD", "USD 0.00")]
    [InlineData(5, "USD", "USD 0.05")]
    [InlineData(-1000, "USD", "USD -10.00")]
    [InlineData(123456789, "EUR", "EUR 1,234,567.89")]
    [InlineData(5000, "JPY", "JPY 5,000")]
    public void FormatsMinorUnits(long minor, string currency, string expected)
        => Assert.Equal(expected, Money.Format(minor, currency));
}

public class InvoiceValidatorTests
{
    private static InvoiceValidationException Fails(Action<Invoice> mutate)
    {
        var inv = SampleInvoice.Create();
        mutate(inv);
        return Assert.Throws<InvoiceValidationException>(() => InvoiceValidator.Validate(inv));
    }

    [Fact]
    public void SampleInvoiceIsValid() => InvoiceValidator.Validate(SampleInvoice.Create());

    [Fact]
    public void InvoiceWithoutLinesAndZeroTotalIsValid()
    {
        var inv = SampleInvoice.Create();
        inv.Lines.Clear();
        inv.Total = 0;
        InvoiceValidator.Validate(inv);
    }

    [Fact]
    public void TotalMustEqualSumOfLines()
    {
        var e = Fails(i => i.Total += 1);
        Assert.Equal(ValidationFailure.InvalidArgument, e.Failure);
        Assert.Contains("add up", e.Message);
    }

    [Fact]
    public void DraftIsAPreconditionFailure()
        => Assert.Equal(ValidationFailure.FailedPrecondition, Fails(i => i.Status = "draft").Failure);

    [Fact]
    public void MalformedRequestBeatsWrongState()
        => Assert.Equal(ValidationFailure.InvalidArgument,
            Fails(i => { i.Status = "draft"; i.CustomerName = ""; }).Failure);

    [Theory]
    [InlineData("")]
    [InlineData("../ten_other")]
    [InlineData("a/b")]
    [InlineData("has space")]
    [InlineData("0123456789012345678901234567890123456789012345678901234567890123456789")]
    public void UnsafeIdsAreRejected(string id)
    {
        Assert.Equal(ValidationFailure.InvalidArgument, Fails(i => i.InvoiceId = id).Failure);
        Assert.Equal(ValidationFailure.InvalidArgument, Fails(i => i.TenantId = id).Failure);
    }

    [Theory]
    [InlineData("usd")]
    [InlineData("US")]
    [InlineData("USDD")]
    [InlineData("")]
    public void BadCurrencyIsRejected(string currency)
        => Assert.Equal(ValidationFailure.InvalidArgument, Fails(i => i.Currency = currency).Failure);

    [Fact]
    public void ReversedPeriodIsRejected()
        => Assert.Equal(ValidationFailure.InvalidArgument,
            Fails(i => (i.PeriodStart, i.PeriodEnd) = (i.PeriodEnd, i.PeriodStart)).Failure);

    [Fact]
    public void MissingPeriodIsRejected()
        => Assert.Equal(ValidationFailure.InvalidArgument, Fails(i => i.PeriodStart = null).Failure);

    [Fact]
    public void AmountOverflowIsRejected()
    {
        var e = Fails(i =>
        {
            i.Lines.Add(new InvoiceLine { LineNo = 4, Kind = "usage", Description = "x", Amount = long.MaxValue });
            i.Lines.Add(new InvoiceLine { LineNo = 5, Kind = "usage", Description = "y", Amount = long.MaxValue });
        });
        Assert.Contains("overflow", e.Message);
    }

    [Fact]
    public void TooManyLinesAreRejected()
    {
        var e = Fails(i =>
        {
            for (var n = 4; n <= InvoiceValidator.MaxLines + 4; n++)
                i.Lines.Add(new InvoiceLine { LineNo = n, Kind = "usage", Description = "x", Amount = 0 });
        });
        Assert.Contains("at most", e.Message);
    }
}

public class InvoiceRendererTests
{
    private static bool IsPdf(byte[] b) => b.Length > 5 && Encoding.ASCII.GetString(b, 0, 5) == "%PDF-";

    [Fact]
    public void SampleRendersToPdf()
    {
        var pdf = InvoiceRenderer.Render(SampleInvoice.Create());
        Assert.True(IsPdf(pdf));
        Assert.True(pdf.Length > 1000);
    }

    [Fact]
    public void InvoiceWithoutLinesRenders()
    {
        var inv = SampleInvoice.Create();
        inv.Lines.Clear();
        inv.Total = 0;
        Assert.True(IsPdf(InvoiceRenderer.Render(inv)));
    }

    [Fact]
    public void InvoiceSpanningManyPagesRenders()
    {
        var inv = SampleInvoice.Create();
        for (var n = 4; n <= 300; n++)
            inv.Lines.Add(new InvoiceLine { LineNo = n, Kind = "usage", Meter = "m", Description = $"Line {n}", Quantity = n, Amount = n });
        inv.Total = inv.Lines.Sum(l => l.Amount);
        InvoiceValidator.Validate(inv);
        Assert.True(IsPdf(InvoiceRenderer.Render(inv)));
    }

    [Theory]
    [InlineData("Acme Šabac d.o.o.")]
    [InlineData("Đorđe Čačak")]
    [InlineData("Ćirilica Žiža")]
    [InlineData("Zürich AG")]
    public void LatinExtendedNamesRender(string customer)
    {
        var inv = SampleInvoice.Create();
        inv.CustomerName = customer;
        Assert.True(IsPdf(InvoiceRenderer.Render(inv)));
    }
}