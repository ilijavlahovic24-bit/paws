using System.Runtime.CompilerServices;
using Paws.Invoicing.Storage;
using QuestPDF.Infrastructure;

namespace Paws.Invoicing.Tests;

internal static class TestSetup
{
    // Runs once when the test assembly loads, before any test.
    [ModuleInitializer]
    internal static void Init() => QuestPDF.Settings.License = LicenseType.Community;
}

/// <summary>In-memory store. PutIfAbsent is atomic, like a store with conditional writes.</summary>
public sealed class FakeObjectStore : IObjectStore
{
    private readonly object _lock = new();
    private readonly Dictionary<string, byte[]> _objects = new();
    private int _putAttempts;
    private int _successfulPuts;

    public int PutAttempts => Volatile.Read(ref _putAttempts);
    public int SuccessfulPuts => Volatile.Read(ref _successfulPuts);

    public IReadOnlyDictionary<string, byte[]> Snapshot()
    {
        lock (_lock) return new Dictionary<string, byte[]>(_objects);
    }

    public Task EnsureBucketAsync(CancellationToken ct) => Task.CompletedTask;

    public Task<long?> GetSizeAsync(string key, CancellationToken ct)
    {
        lock (_lock) return Task.FromResult(_objects.TryGetValue(key, out var d) ? (long?)d.Length : null);
    }

    public Task<bool> PutIfAbsentAsync(string key, byte[] data, string contentType, CancellationToken ct)
    {
        Interlocked.Increment(ref _putAttempts);
        lock (_lock)
        {
            if (_objects.ContainsKey(key)) return Task.FromResult(false);
            _objects[key] = data.ToArray();
        }
        Interlocked.Increment(ref _successfulPuts);
        return Task.FromResult(true);
    }

    public Task<byte[]?> GetAsync(string key, CancellationToken ct)
    {
        lock (_lock) return Task.FromResult(_objects.TryGetValue(key, out var d) ? d.ToArray() : null);
    }
}