using System.Globalization;

namespace Paws.Invoicing.Rendering;

public static class Money
{
    // Currencies whose minor unit is the whole unit (no cents).
    private static readonly HashSet<string> ZeroDecimal = new() { "JPY", "KRW", "VND", "CLP" };

    /// <summary>Formats an amount in minor units (e.g. cents) as "USD 1,234.50".</summary>
    public static string Format(long minor, string currency)
    {
        var zero = ZeroDecimal.Contains(currency);
        var value = zero ? (decimal)minor : minor / 100m; // decimal is exact for any long
        // InvariantCulture: the output must not depend on the server's regional settings.
        return $"{currency} {value.ToString(zero ? "N0" : "N2", CultureInfo.InvariantCulture)}";
    }
}