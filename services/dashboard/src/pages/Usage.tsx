import { useEffect, useMemo, useState } from "react";
import { getUsage, type UsageBucket } from "../api/client";
import UsageChart from "../components/UsageChart";
import { formatInt } from "../lib/format";
import { useSession } from "../lib/session";
import { groupByMeter, pickGranularity, series, totals } from "../lib/usage";

const HOUR = 3_600_000;
const RANGES = [
  { id: "24h", label: "Last 24 hours", ms: 24 * HOUR },
  { id: "7d", label: "Last 7 days", ms: 7 * 24 * HOUR },
  { id: "30d", label: "Last 30 days", ms: 30 * 24 * HOUR },
] as const;
type RangeId = (typeof RANGES)[number]["id"];

export default function Usage() {
  const { key, reportError } = useSession();
  const [rangeId, setRangeId] = useState<RangeId>("7d");
  const [meter, setMeter] = useState("all");
  const [buckets, setBuckets] = useState<UsageBucket[] | null>(null);
  const [win, setWin] = useState<{ from: number; to: number } | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    if (!key) return;
    let cancelled = false;
    const range = RANGES.find((r) => r.id === rangeId)!;
    const to = Math.ceil(Date.now() / HOUR) * HOUR; // include the current, still running hour
    const from = to - range.ms;

    setLoading(true);
    setError(null);
    getUsage(key, new Date(from), new Date(to))
      .then((r) => {
        if (cancelled) return;
        setBuckets(r.buckets);
        setWin({ from, to });
      })
      .catch((e) => {
        if (!cancelled) setError(reportError(e));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true; // a slower, older response must not overwrite a newer one
    };
  }, [key, rangeId, reload, reportError]);

  const view = useMemo(() => {
    if (!buckets || !win) return null;
    const byMeter = groupByMeter(buckets);
    return { granularity: pickGranularity(win.from, win.to), byMeter, meters: [...byMeter.keys()], win };
  }, [buckets, win]);

  const selected = view && view.meters.includes(meter) ? meter : "all";
  const shown = view ? view.meters.filter((m) => selected === "all" || m === selected) : [];

  return (
    <>
      <div className="toolbar">
        <h2>Usage</h2>
        <span className="spacer" />
        <select value={rangeId} onChange={(e) => setRangeId(e.target.value as RangeId)} aria-label="Time range">
          {RANGES.map((r) => (
            <option key={r.id} value={r.id}>
              {r.label}
            </option>
          ))}
        </select>
        <select value={selected} onChange={(e) => setMeter(e.target.value)} aria-label="Meter">
          <option value="all">All meters</option>
          {view?.meters.map((m) => (
            <option key={m} value={m}>
              {m}
            </option>
          ))}
        </select>
        <button onClick={() => setReload((n) => n + 1)} disabled={loading}>
          {loading ? "Loading…" : "Refresh"}
        </button>
      </div>

      {error && <p className="error">{error}</p>}
      {view && view.meters.length === 0 && !loading && <p className="muted">No usage in this period.</p>}

      {view &&
        shown.map((m) => {
          const list = view.byMeter.get(m)!;
          const sum = totals(list);
          return (
            <section className="card" key={m}>
              <div className="toolbar">
                <h3>{m}</h3>
                <span className="spacer" />
                <span className="muted">
                  {formatInt(sum.quantity)} units · {formatInt(sum.events)} events · per {view.granularity} (UTC)
                </span>
              </div>
              <UsageChart points={series(list, view.granularity, view.win.from, view.win.to)} />
            </section>
          );
        })}
    </>
  );
}