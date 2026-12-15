using Microsoft.AspNetCore.Server.Kestrel.Core;
using Paws.Invoicing.Services;

var builder = WebApplication.CreateBuilder(args);

// gRPC needs HTTP/2. Without TLS the server must be told explicitly to speak HTTP/2 only.
var port = int.Parse(Environment.GetEnvironmentVariable("INVOICING_GRPC_PORT") ?? "9092");
builder.WebHost.ConfigureKestrel(o =>
    o.ListenAnyIP(port, listen => listen.Protocols = HttpProtocols.Http2));

builder.Services.AddGrpc();

var app = builder.Build();
app.MapGrpcService<InvoicingGrpcService>();
app.Run();