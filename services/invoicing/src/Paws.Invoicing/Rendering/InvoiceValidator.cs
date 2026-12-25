using System.Text.RegularExpressions;
using Paws.V1;

namespace Paws.Invoicing.Rendering;

public enum ValidationFailure
{
    InvalidArgument,     // the request is malformed or inconsistent
    FailedPrecondition,  // the request is well-formed, but the invoice is in the wrong state
}

public sealed class InvoiceValidationException : Exception
{
    public ValidationFailure Failure { get; }

    public InvoiceValidationException(ValidationFailure failure, string message) : base(message)
        => Failure = failure;
}

/// <summary>
/// Pure checks, no I/O. The service does not compute prices; it only verifies that
/// the numbers it was given are consistent before they are printed on a document.
/// </summary>
public static class InvoiceValidator
{
    // IDs end up in object-store keys, so only a safe alphabet is allowed
    // (this blocks path traversal such as "../other-tenant").
    private static readonly Regex IdRe = new("^[A-Za-z0-9_-]{1,64}$", RegexOptions.Compiled);
    private static readonly Regex CurrencyRe = new("^[A-Z]{3}$", RegexOptions.Compiled);
    /// <summary>True if the id is safe to use inside an object-store key.</summary>
    public static bool IsSafeId(string id) => IdRe.IsMatch(id);
    public const int MaxLines = 500;

    private static InvoiceValidationException Invalid(string msg) => new(ValidationFailure.InvalidArgument, msg);

    public static void Validate(Invoice inv)
    {
        if (!IdRe.IsMatch(inv.InvoiceId)) throw Invalid("invoice_id must match [A-Za-z0-9_-]{1,64}");
        if (!IdRe.IsMatch(inv.TenantId)) throw Invalid("tenant_id must match [A-Za-z0-9_-]{1,64}");
        if (inv.CustomerName.Length is 0 or > 200) throw Invalid("customer_name is required (max 200 characters)");
        if (!CurrencyRe.IsMatch(inv.Currency)) throw Invalid("currency must be a 3-letter uppercase code");
        if (inv.PeriodStart is null || inv.PeriodEnd is null) throw Invalid("period_start and period_end are required");
        if (inv.PeriodStart.ToDateTime() >= inv.PeriodEnd.ToDateTime()) throw Invalid("period_start must be before period_end");
        if (inv.Lines.Count > MaxLines) throw Invalid($"at most {MaxLines} lines are supported");

        // Well-formed but not final: a different kind of error than a malformed request.
        if (inv.Status != "finalized")
            throw new InvoiceValidationException(ValidationFailure.FailedPrecondition,
                $"invoice {inv.InvoiceId} is '{inv.Status}', only finalized invoices can be rendered");
        if (inv.FinalizedAt is null) throw Invalid("finalized_at is required for a finalized invoice");

        long sum = 0;
        try
        {
            checked { foreach (var line in inv.Lines) sum += line.Amount; }
        }
        catch (OverflowException)
        {
            throw Invalid("line amounts overflow");
        }
        if (sum != inv.Total)
            throw Invalid($"lines add up to {sum} but total is {inv.Total}");
    }
}