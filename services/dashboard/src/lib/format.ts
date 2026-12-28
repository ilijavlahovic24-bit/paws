const intFormat = new Intl.NumberFormat("en-US");

export function formatInt(n: number): string {
  return intFormat.format(n);
}

/**
 * Formats an amount in minor units (cents). The number of decimals comes from the currency
 * itself (USD 2, JPY 0), so 5000 JPY is not shown as 50.00.
 */
export function formatMoney(minor: number, currency: string): string {
  try {
    const fmt = new Intl.NumberFormat("en-US", { style: "currency", currency });
    const digits = fmt.resolvedOptions().maximumFractionDigits ?? 2;
    return fmt.format(minor / 10 ** digits);
  } catch {
    return `${currency} ${minor}`; // malformed currency code: show the raw amount, never crash
  }
}

export function formatDay(iso: string): string {
  return new Date(iso).toISOString().slice(0, 10);
}

/** The period is [start, end): show the last included day, not the exclusive end. */
export function formatPeriod(startIso: string, endIso: string): string {
  const last = new Date(Date.parse(endIso) - 1).toISOString().slice(0, 10);
  return `${formatDay(startIso)} – ${last}`;
}