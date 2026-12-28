// Pure functions behind the usage charts. No React, no network: easy to test.

export interface Bucket {
  meter: string;
  bucket_start: string; // RFC 3339, start of the hour (UTC)
  quantity: number;
  event_count: number;
}

export type Granularity = "hour" | "day";

export interface Point {
  t: number; // start of the interval, ms since epoch (UTC)
  label: string;
  quantity: number;
  events: number;
}

export const HOUR_MS = 3_600_000;
export const DAY_MS = 24 * HOUR_MS;

const stepOf = (g: Granularity) => (g === "hour" ? HOUR_MS : DAY_MS);

/** Up to 48 hours: one bar per hour; longer ranges: one bar per UTC day. */
export function pickGranularity(fromMs: number, toMs: number): Granularity {
  return toMs - fromMs <= 48 * HOUR_MS ? "hour" : "day";
}

/** Start of the hour / UTC day that contains the instant. */
export function floorTo(ms: number, g: Granularity): number {
  const step = stepOf(g);
  return Math.floor(ms / step) * step;
}

export function label(ms: number, g: Granularity): string {
  const iso = new Date(ms).toISOString(); // always UTC
  return g === "day" ? iso.slice(0, 10) : `${iso.slice(5, 10)} ${iso.slice(11, 13)}:00`;
}

/** Buckets grouped by meter; meters are sorted by name so the page layout is stable. */
export function groupByMeter(buckets: Bucket[]): Map<string, Bucket[]> {
  const grouped = new Map<string, Bucket[]>();
  for (const b of buckets) {
    const list = grouped.get(b.meter);
    if (list) list.push(b);
    else grouped.set(b.meter, [b]);
  }
  return new Map([...grouped.entries()].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
}

/**
 * One point per interval in [from, to), with zero-filled gaps. A missing interval means
 * "no usage", and a chart without it would draw a misleading shortcut between neighbours.
 */
export function series(buckets: Bucket[], g: Granularity, fromMs: number, toMs: number): Point[] {
  const sums = new Map<number, { quantity: number; events: number }>();
  for (const b of buckets) {
    const t = floorTo(Date.parse(b.bucket_start), g);
    const cur = sums.get(t) ?? { quantity: 0, events: 0 };
    cur.quantity += b.quantity;
    cur.events += b.event_count;
    sums.set(t, cur);
  }

  const out: Point[] = [];
  for (let t = floorTo(fromMs, g); t < toMs; t += stepOf(g)) {
    const s = sums.get(t);
    out.push({ t, label: label(t, g), quantity: s?.quantity ?? 0, events: s?.events ?? 0 });
  }
  return out;
}

export function totals(buckets: Bucket[]): { quantity: number; events: number } {
  let quantity = 0;
  let events = 0;
  for (const b of buckets) {
    quantity += b.quantity;
    events += b.event_count;
  }
  return { quantity, events };
}