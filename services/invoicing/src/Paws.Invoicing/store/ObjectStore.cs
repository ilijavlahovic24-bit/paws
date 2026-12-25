using System.Net;
using Amazon.Runtime;
using Amazon.S3;
using Amazon.S3.Model;

namespace Paws.Invoicing.Storage;

/// <summary>What the invoicing service needs from a store. Tests replace it with an in-memory fake.</summary>
public interface IObjectStore
{
    /// <summary>Creates the bucket if it does not exist (waits a while for the store to start).</summary>
    Task EnsureBucketAsync(CancellationToken ct);

    /// <summary>Size of the object in bytes, or null if it does not exist.</summary>
    Task<long?> GetSizeAsync(string key, CancellationToken ct);

    /// <summary>Writes the object only if the key is free. Returns false if it already existed.</summary>
    Task<bool> PutIfAbsentAsync(string key, byte[] data, string contentType, CancellationToken ct);

    /// <summary>Returns the object, or null if it does not exist.</summary>
    Task<byte[]?> GetAsync(string key, CancellationToken ct);
}

public static class InvoiceKeys
{
    // One prefix per tenant. Ids are validated (safe alphabet) before they reach this method.
    public static string Pdf(string tenantId, string invoiceId) => $"invoices/{tenantId}/{invoiceId}.pdf";
}

public sealed class S3Options
{
    public string Endpoint { get; init; } = "http://localhost:8333";
    public string AccessKey { get; init; } = "";
    public string SecretKey { get; init; } = "";
    public string Bucket { get; init; } = "paws-invoices";

    public static S3Options FromEnvironment()
    {
        var access = Environment.GetEnvironmentVariable("S3_ACCESS_KEY");
        var secret = Environment.GetEnvironmentVariable("S3_SECRET_KEY");
        if (string.IsNullOrEmpty(access) || string.IsNullOrEmpty(secret))
            throw new InvalidOperationException("S3_ACCESS_KEY and S3_SECRET_KEY must be set");

        return new S3Options
        {
            Endpoint = Environment.GetEnvironmentVariable("S3_ENDPOINT") ?? "http://localhost:8333",
            AccessKey = access,
            SecretKey = secret,
            Bucket = Environment.GetEnvironmentVariable("S3_BUCKET") ?? "paws-invoices",
        };
    }
}

public sealed class S3ObjectStore : IObjectStore, IDisposable
{
    private readonly AmazonS3Client _s3;
    private readonly string _bucket;

    public S3ObjectStore(S3Options o)
    {
        _bucket = o.Bucket;
        var cfg = new AmazonS3Config
        {
            ServiceURL = o.Endpoint,
            ForcePathStyle = true,                 // http://host/bucket/key, not http://bucket.host/key
            AuthenticationRegion = "us-east-1",    // needed for request signing, the value is arbitrary here
            // S3-compatible stores often do not know the newest checksum headers.
            RequestChecksumCalculation = RequestChecksumCalculation.WHEN_REQUIRED,
            ResponseChecksumValidation = ResponseChecksumValidation.WHEN_REQUIRED,
        };
        _s3 = new AmazonS3Client(new BasicAWSCredentials(o.AccessKey, o.SecretKey), cfg);
    }

    public async Task EnsureBucketAsync(CancellationToken ct)
    {
        for (var attempt = 1; ; attempt++)
        {
            try
            {
                await _s3.PutBucketAsync(new PutBucketRequest { BucketName = _bucket }, ct);
                return;
            }
            catch (AmazonS3Exception e) when (e.ErrorCode is "BucketAlreadyOwnedByYou" or "BucketAlreadyExists")
            {
                return; // already there: that is the desired state
            }
            catch (Exception e) when (attempt < 10 && (e is AmazonServiceException || e is HttpRequestException))
            {
                // The store may still be starting (docker compose up just ran): wait and retry.
                Console.WriteLine($"object store not ready ({e.GetType().Name}), retry {attempt}/10");
                await Task.Delay(TimeSpan.FromSeconds(2), ct);
            }
        }
    }

    public async Task<long?> GetSizeAsync(string key, CancellationToken ct)
    {
        try
        {
            var meta = await _s3.GetObjectMetadataAsync(_bucket, key, ct);
            return meta.ContentLength;
        }
        catch (AmazonS3Exception e) when (e.StatusCode == HttpStatusCode.NotFound)
        {
            return null;
        }
    }

    public async Task<bool> PutIfAbsentAsync(string key, byte[] data, string contentType, CancellationToken ct)
    {
        if (await GetSizeAsync(key, ct) is not null) return false;

        // Two concurrent callers can both pass the check above. That is harmless:
        // both write the same invoice, so the later write only replaces identical content.
        using var body = new MemoryStream(data);
        await _s3.PutObjectAsync(new PutObjectRequest
        {
            BucketName = _bucket,
            Key = key,
            InputStream = body,
            ContentType = contentType,
        }, ct);
        return true;
    }

    public async Task<byte[]?> GetAsync(string key, CancellationToken ct)
    {
        try
        {
            using var resp = await _s3.GetObjectAsync(_bucket, key, ct);
            using var ms = new MemoryStream();
            await resp.ResponseStream.CopyToAsync(ms, ct);
            return ms.ToArray();
        }
        catch (AmazonS3Exception e) when (e.StatusCode == HttpStatusCode.NotFound)
        {
            return null;
        }
    }

    public void Dispose() => _s3.Dispose();
}