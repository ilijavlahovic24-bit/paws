import { Navigate, Outlet } from "react-router-dom";
import { useSession } from "../lib/session";

export default function RequireAuth() {
  const { key, ready } = useSession();
  if (!ready) return <p className="muted pad">Loading…</p>;
  return key ? <Outlet /> : <Navigate to="/login" replace />;
}