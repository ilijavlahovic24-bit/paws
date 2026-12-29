using DotNetEnv;
using Microsoft.AspNetCore.Server.Kestrel.Core;
using OpenTelemetry;
using OpenTelemetry.Metrics;
using OpenTelemetry.Resources;
using OpenTelemetry.Trace;
using Paws.Invoicing.Rendering;
using Paws.Invoicing.Services;
using Paws.Invoicing.Storage;
using QuestPDF.Infrastructure;

// Load .env from the project root (walks up from the current folder).
// NoClobber: variables already set in the real environment win over the file.
Env.NoClobber().TraversePath().Load();

// QuestPDF Community License: free for individuals and organizations under USD 1M annual gross revenue.
QuestPDF.Settings.License = LicenseType.Community;

// Dev helper: render the sample invoice to a file and exit.
//   dotnet run --project src\Paws.Invoicing -- --sample sample.pdf
if (args.Length == 2 && args[0] == "--sample")
{
    var sample = SampleInvoice.Create();
    InvoiceValidator.Validate(sample);
    File.WriteAllBytes(args[1], InvoiceRenderer.Render(sample));
    Console.WriteLine($"Wrote {args[1]}");
    return;
}

// Dev helper: check the object store (write, repeated write, read back) and exit.
//   dotnet run --project src\Paws.Invoicing -- --store-smoke
if (args.Length == 1 && args[0] == "--store-smoke")
{
    using var store = new S3ObjectStore(S3Options.FromEnvironment());
    var ct = CancellationToken.None;
    await store.EnsureBucketAsync(ct);

    var inv = SampleInvoice.Create();
    var key = InvoiceKeys.Pdf(inv.TenantId, inv.InvoiceId + "_smoke");
    var pdf = InvoiceRenderer.Render(inv);

    Console.WriteLine($"first write  -> created = {await store.PutIfAbsentAsync(key, pdf, "application/pdf", ct)}");
    Console.WriteLine($"second write -> created = {await store.PutIfAbsentAsync(key, pdf, "application/pdf", ct)}");

    var back = await store.GetAsync(key, ct);
    Console.WriteLine($"read back    -> {back?.Length} bytes, identical = {back is not null && back.SequenceEqual(pdf)}");
    Console.WriteLine($"missing key  -> {(await store.GetAsync(key + "_nope", ct) is null ? "null (ok)" : "UNEXPECTED")}");
    return;
}

var builder = WebApplication.CreateBuilder(args);

// gRPC needs HTTP/2. Without TLS the server must be told explicitly to speak HTTP/2 only.
var port = int.Parse(Environment.GetEnvironmentVariable("INVOICING_GRPC_PORT") ?? "9092");
builder.WebHost.ConfigureKestrel(o =>
    o.ListenAnyIP(port, listen => listen.Protocols = HttpProtocols.Http2));

builder.Services.AddGrpc();

// Traces and metrics. Endpoint comes from OTEL_EXPORTER_OTLP_ENDPOINT.
builder.Services.AddOpenTelemetry()
    .ConfigureResource(r => r.AddService("invoicing"))
    .WithTracing(t => t
        .AddAspNetCoreInstrumentation()   // incoming gRPC calls
        .AddHttpClientInstrumentation())  // outgoing S3 calls
    .WithMetrics(m => m
        .AddAspNetCoreInstrumentation()
        .AddHttpClientInstrumentation())
    .UseOtlpExporter();

builder.Services.AddSingleton(S3Options.FromEnvironment());
builder.Services.AddSingleton<IObjectStore, S3ObjectStore>();
builder.Services.AddSingleton<InvoiceService>();

var app = builder.Build();

// Fail fast: if the store is unreachable, the service must not start pretending it works.
await app.Services.GetRequiredService<IObjectStore>().EnsureBucketAsync(CancellationToken.None);

app.MapGrpcService<InvoicingGrpcService>();
app.Run();