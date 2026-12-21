using Microsoft.AspNetCore.Server.Kestrel.Core;
using Paws.Invoicing.Rendering;
using Paws.Invoicing.Services;
using QuestPDF.Infrastructure;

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

var builder = WebApplication.CreateBuilder(args);

// gRPC needs HTTP/2. Without TLS the server must be told explicitly to speak HTTP/2 only.
var port = int.Parse(Environment.GetEnvironmentVariable("INVOICING_GRPC_PORT") ?? "9092");
builder.WebHost.ConfigureKestrel(o =>
    o.ListenAnyIP(port, listen => listen.Protocols = HttpProtocols.Http2));

builder.Services.AddGrpc();

var app = builder.Build();
app.MapGrpcService<InvoicingGrpcService>();
app.Run();