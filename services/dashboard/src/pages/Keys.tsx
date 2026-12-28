import { useEffect, useState } from "react";
import { listKeys, revokeKey, rotateKey, type ApiKeyInfo } from "../api/client";
import { formatDay } from "../lib/format";
import { useSession } from "../lib/session";

export default function Keys() {
  const { key, me, logout, replaceKey, reportError } = useSession();
  const [keys, setKeys] = useState<ApiKeyInfo[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [revokeOld, setRevokeOld] = useState(true);
  const [fresh, setFresh] = useState<string | null>(null); // a new key, shown only once
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    if (!key) return;
    let cancelled = false;
    listKeys(key)
      .then((r) => {
        if (!cancelled) setKeys(r.keys);
      })
      .catch((e) => {
        if (!cancelled) setError(reportError(e));
      });
    return () => {
      cancelled = true;
    };
  }, [key, reload, reportError]);

  async function rotate() {
    if (!key) return;
    if (revokeOld && !window.confirm("The current key stops working immediately. Anything else that uses it must switch to the new key. Continue?")) return;
    setBusy(true);
    setError(null);
    try {
      const r = await rotateKey(key, revokeOld);
      setFresh(r.key);
      setCopied(false);
      if (r.revoked_key_id) await replaceKey(r.key); // keep this browser signed in with the new key
      else setReload((n) => n + 1);
    } catch (e) {
      setError(reportError(e));
    } finally {
      setBusy(false);
    }
  }

  async function revoke(id: string) {
    if (!key) return;
    if (!window.confirm("Revoke this key? This cannot be undone.")) return;
    setError(null);
    try {
      await revokeKey(key, id);
      if (id === me?.key_id) logout(); // the key of this very session is gone
      else setReload((n) => n + 1);
    } catch (e) {
      setError(reportError(e));
    }
  }

  async function copy() {
    if (!fresh) return;
    try {
      await navigator.clipboard.writeText(fresh);
      setCopied(true);
    } catch {
      setError("Could not access the clipboard. Select and copy the key manually.");
    }
  }

  return (
    <>
      <h2>API keys</h2>
      {error && <p className="error">{error}</p>}

      {fresh && (
        <div className="card warn">
          <strong>Your new API key</strong>
          <p>Copy it now. It is shown only once and cannot be retrieved later.</p>
          <code className="secret">{fresh}</code>
          <div className="row">
            <button onClick={copy}>{copied ? "Copied" : "Copy"}</button>
            <button className="link" onClick={() => setFresh(null)}>
              I saved it
            </button>
          </div>
        </div>
      )}

      <div className="card">
        <div className="toolbar">
          <label className="check">
            <input type="checkbox" checked={revokeOld} onChange={(e) => setRevokeOld(e.target.checked)} />
            Revoke the current key immediately
          </label>
          <span className="spacer" />
          <button onClick={rotate} disabled={busy}>
            {busy ? "Rotating…" : "Rotate key"}
          </button>
        </div>
        <p className="muted">
          Leave the box unchecked to keep both keys working while you move your systems over, then revoke the old one below.
        </p>
      </div>

      {keys && (
        <table className="card">
          <thead>
            <tr>
              <th>Key</th>
              <th>Created</th>
              <th>Status</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {keys.map((k) => (
              <tr key={k.id}>
                <td>
                  <code>{k.prefix}</code> {k.current && <span className="badge active">this session</span>}
                </td>
                <td>{formatDay(k.created_at)}</td>
                <td>
                  <span className={`badge ${k.revoked_at ? "revoked" : "active"}`}>{k.revoked_at ? "revoked" : "active"}</span>
                </td>
                <td>{!k.revoked_at && <button onClick={() => revoke(k.id)}>Revoke</button>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  );
}