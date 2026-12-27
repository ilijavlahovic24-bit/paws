using System.Text;
using Grpc.Core;
using Paws.Invoicing.Rendering;
using Paws.Invoicing.Services;

namespace Paws.Invoicing.Tests;

public class InvoiceServiceTests
{
    private static (InvoiceService svc, FakeObjectStore store) Create()
    {
        var store = new FakeObjectStore();
        return (new InvoiceService(store), store);
    }

    [Fact]
    public async Task RenderStoresPdfUnderTenantPrefix()
    {
        var (svc, store) = Create();

        var r = await svc.RenderAsync(SampleInvoice.Create(), default);

        Assert.True(r.Created);
        Assert.Equal("invoices/ten_sample/inv_sample0001.pdf", r.ObjectKey);
        var stored = Assert.Single(store.Snapshot());
        Assert.Equal(r.ObjectKey, stored.Key);
        Assert.Equal(stored.Value.Length, r.SizeBytes);
        Assert.Equal("%PDF-", Encoding.ASCII.GetString(stored.Value, 0, 5));
    }

    [Fact]
    public async Task RenderIsIdempotent()
    {
        var (svc, store) = Create();
        var inv = SampleInvoice.Create();

        var first = await svc.RenderAsync(inv, default);
        var second = await svc.RenderAsync(inv, default);

        Assert.True(first.Created);
        Assert.False(second.Created);
        Assert.Equal(first.SizeBytes, second.SizeBytes);
        Assert.Equal(1, store.PutAttempts); // the second call must not even try to write
    }

    [Fact]
    public async Task InvalidInvoiceStoresNothing()
    {
        var (svc, store) = Create();
        var inv = SampleInvoice.Create();
        inv.Status = "draft";

        await Assert.ThrowsAsync<InvoiceValidationException>(() => svc.RenderAsync(inv, default));

        Assert.Empty(store.Snapshot());
        Assert.Equal(0, store.PutAttempts);
    }

    [Fact]
    public async Task ConcurrentRendersCreateExactlyOneObject()
    {
        var (svc, store) = Create();
        var inv = SampleInvoice.Create();

        var results = await Task.WhenAll(Enumerable.Range(0, 8)
            .Select(_ => Task.Run(() => svc.RenderAsync(inv, default))));

        Assert.Equal(1, results.Count(r => r.Created));
        Assert.Equal(1, store.SuccessfulPuts);
        Assert.Single(store.Snapshot());
    }

    [Fact]
    public async Task GetReturnsTheStoredBytes()
    {
        var (svc, store) = Create();
        await svc.RenderAsync(SampleInvoice.Create(), default);

        var pdf = await svc.GetPdfAsync("ten_sample", "inv_sample0001", default);

        Assert.Equal(store.Snapshot().Values.Single(), pdf);
    }

    [Fact]
    public async Task SameInvoiceIdOfAnotherTenantIsAnotherObject()
    {
        var (svc, store) = Create();
        var a = SampleInvoice.Create();
        var b = SampleInvoice.Create();
        b.TenantId = "ten_other";

        await svc.RenderAsync(a, default);
        await svc.RenderAsync(b, default);

        Assert.Equal(2, store.Snapshot().Count);
        await Assert.ThrowsAsync<InvoiceNotFoundException>(() => svc.GetPdfAsync("ten_third", a.InvoiceId, default));
    }

    [Fact]
    public async Task GetOfUnknownInvoiceIsNotFound()
    {
        var (svc, _) = Create();
        await Assert.ThrowsAsync<InvoiceNotFoundException>(() => svc.GetPdfAsync("ten_sample", "inv_missing", default));
    }

    [Theory]
    [InlineData("../ten_other", "inv_1")]
    [InlineData("ten_sample", "a/b")]
    [InlineData("", "inv_1")]
    public async Task GetWithUnsafeIdsIsRejected(string tenant, string invoice)
    {
        var (svc, _) = Create();
        var e = await Assert.ThrowsAsync<InvoiceValidationException>(() => svc.GetPdfAsync(tenant, invoice, default));
        Assert.Equal(ValidationFailure.InvalidArgument, e.Failure);
    }
}

public class GrpcErrorsTests
{
    [Fact]
    public void MapsInvalidArgument() => Assert.Equal(StatusCode.InvalidArgument,
        GrpcErrors.ToRpc(new InvoiceValidationException(ValidationFailure.InvalidArgument, "x"))!.StatusCode);

    [Fact]
    public void MapsFailedPrecondition() => Assert.Equal(StatusCode.FailedPrecondition,
        GrpcErrors.ToRpc(new InvoiceValidationException(ValidationFailure.FailedPrecondition, "x"))!.StatusCode);

    [Fact]
    public void MapsNotFound() => Assert.Equal(StatusCode.NotFound,
        GrpcErrors.ToRpc(new InvoiceNotFoundException("x"))!.StatusCode);

    [Fact]
    public void MapsStorageFailuresToUnavailable()
    {
        Assert.Equal(StatusCode.Unavailable, GrpcErrors.ToRpc(new HttpRequestException("down"))!.StatusCode);
        Assert.Equal(StatusCode.Unavailable, GrpcErrors.ToRpc(new Amazon.Runtime.AmazonServiceException("down"))!.StatusCode);
    }

    [Fact]
    public void UnexpectedExceptionsAreNotMapped() => Assert.Null(GrpcErrors.ToRpc(new InvalidOperationException("bug")));
}