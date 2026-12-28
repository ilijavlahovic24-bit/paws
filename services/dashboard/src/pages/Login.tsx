import { useState, type FormEvent } from "react";
import { Navigate, useNavigate } from "react-router-dom";
import { API_URL, ApiError } from "../api/client";
import { useSession } from "../lib/session";

export default function Login() {
  const { key, ready, login } = useSession();
  const navigate = useNavigate();
  const [value, setValue] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  if (ready && key) return <Navigate to="/usage" replace />;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await login(value);
      navigate("/usage", { replace: true });
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) setError("Invalid or revoked API key.");
      else if (err instanceof TypeError)
        setError(`Cannot reach the API at ${API_URL}. Is control-plane running, and is this origin allowed by CORS?`);
      else setError("Sign-in failed. Try again.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="center">
      <form className="card login" onSubmit={onSubmit}>
        <h1>Paws</h1>
        <p className="muted">Sign in with your API key.</p>
        <label htmlFor="apikey">API key</label>
        <input
          id="apikey"
          type="password"
          autoComplete="off"
          spellCheck={false}
          placeholder="paws_live_…"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          required
        />
        {error && <p className="error">{error}</p>}
        <button type="submit" disabled={busy || value.trim() === ""}>
          {busy ? "Signing in…" : "Sign in"}
        </button>
      </form>
    </div>
  );
}