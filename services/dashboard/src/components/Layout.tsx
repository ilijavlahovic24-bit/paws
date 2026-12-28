import { NavLink, Outlet } from "react-router-dom";
import { useSession } from "../lib/session";

export default function Layout() {
  const { me, logout } = useSession();
  return (
    <div className="app">
      <header className="topbar">
        <strong className="brand">Paws</strong>
        <nav>
          <NavLink to="/usage">Usage</NavLink>
          <NavLink to="/invoices">Invoices</NavLink>
          <NavLink to="/keys">API keys</NavLink>
        </nav>
        <span className="spacer" />
        <span className="muted">{me?.tenant_name ?? "…"}</span>
        <button className="link" onClick={logout}>
          Sign out
        </button>
      </header>
      <main className="content">
        <Outlet />
      </main>
    </div>
  );
}