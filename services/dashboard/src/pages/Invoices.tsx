import { Fragment, useEffect, useState } from "react";
import {
  ApiError,
  downloadInvoicePdf,
  getInvoice,
  listInvoices,
  type InvoiceDetail,
  type InvoiceSummary,
} from "../api/client";
import { formatInt, formatMoney, formatPeriod } from "../lib/format";
import { useSession } from "../lib/session";

function Lines({ d }: { d: InvoiceDetail }) {
  return (
    <table className="lines">
      <thead>
        <tr>
          <th>#</th>
          <th>Description</th>
          <th className="num">Qty</th>
          <th className="num">Amount</th>
        </tr>
      </thead>
      <tbody>
        {d.lines.map((l) => (
          <tr key={l.line_no}>
            <td>{l.line_no}</td>
            <td>
              {l.description}
              {l.kind === "correction" && <span className="badge correction">correction</span>}
            </td>
            <td className="num">
              {l.kind === "correction" && l.quantity > 0 ? "+" : ""}
              {formatInt(l.quantity)}
            </td>
            <td className="num">{formatMoney(l.amount, d.currency)}</td>
          </tr>
        ))}
        <tr className="total">
          <td colSpan={3}>Total</td>
          <td className="num">{formatMoney(d.total, d.currency)}</td>
        </tr>
      </tbody>
    </table>
  );
}

export default function Invoices() {
  const { key, reportError } = useSession();
  const [items, setItems] = useState<InvoiceSummary[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  const [detail, setDetail] = useState<InvoiceDetail | null>(null);
  const [busyPdf, setBusyPdf] = useState<string | null>(null);

  useEffect(() => {
    if (!key) return;
    let cancelled = false;
    listInvoices(key)
      .then((r) => {
        if (!cancelled) setItems(r.invoices);
      })
      .catch((e) => {
        if (!cancelled) setError(reportError(e));
      });
    return () => {
      cancelled = true;
    };
  }, [key, reportError]);

  async function toggle(id: string) {
    if (!key) return;
    if (open === id) {
      setOpen(null);
      setDetail(null);
      return;
    }
    setOpen(id);
    setDetail(null);
    setError(null);
    try {
      setDetail(await getInvoice(key, id));
    } catch (e) {
      setError(reportError(e));
    }
  }

  async function downloadPdf(inv: InvoiceSummary) {
    if (!key) return;
    setBusyPdf(inv.id);
    setNotice(null);
    setError(null);
    try {
      const blob = await downloadInvoicePdf(key, inv.id);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `${inv.id}.pdf`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10_000);
    } catch (e) {
      if (e instanceof ApiError && e.status === 503) setNotice("The PDF service is busy. Try again in a moment.");
      else setError(reportError(e));
    } finally {
      setBusyPdf(null);
    }
  }

  return (
    <>
      <h2>Invoices</h2>
      {error && <p className="error">{error}</p>}
      {notice && <p className="notice">{notice}</p>}
      {items && items.length === 0 && <p className="muted">No invoices yet.</p>}

      {items && items.length > 0 && (
        <table className="card">
          <thead>
            <tr>
              <th>Period (UTC)</th>
              <th>Status</th>
              <th className="num">Total</th>
              <th />
              <th />
            </tr>
          </thead>
          <tbody>
            {items.map((inv) => (
              <Fragment key={inv.id}>
                <tr>
                  <td>{formatPeriod(inv.period_start, inv.period_end)}</td>
                  <td>
                    <span className={`badge ${inv.status}`}>{inv.status}</span>
                  </td>
                  <td className="num">{formatMoney(inv.total, inv.currency)}</td>
                  <td>
                    <button className="link" onClick={() => toggle(inv.id)}>
                      {open === inv.id ? "Hide" : "Details"}
                    </button>
                  </td>
                  <td>
                    <button
                      onClick={() => downloadPdf(inv)}
                      disabled={inv.status !== "finalized" || busyPdf === inv.id}
                      title={inv.status === "finalized" ? "Download PDF" : "Available after the invoice is finalized"}
                    >
                      {busyPdf === inv.id ? "…" : "PDF"}
                    </button>
                  </td>
                </tr>
                {open === inv.id && (
                  <tr className="detail">
                    <td colSpan={5}>
                      {detail && detail.id === inv.id ? <Lines d={detail} /> : <span className="muted">Loading…</span>}
                    </td>
                  </tr>
                )}
              </Fragment>
            ))}
          </tbody>
        </table>
      )}
    </>
  );
}