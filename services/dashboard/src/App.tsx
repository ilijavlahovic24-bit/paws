import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import Layout from "./components/Layout";
import RequireAuth from "./components/RequireAuth";
import { SessionProvider } from "./lib/session";
import Invoices from "./pages/Invoices";
import Keys from "./pages/Keys";
import Login from "./pages/Login";
import Usage from "./pages/Usage";

export default function App() {
  return (
    <BrowserRouter>
      <SessionProvider>
        <Routes>
          <Route path="/login" element={<Login />} />
          <Route element={<RequireAuth />}>
            <Route element={<Layout />}>
              <Route path="/usage" element={<Usage />} />
              <Route path="/invoices" element={<Invoices />} />
              <Route path="/keys" element={<Keys />} />
            </Route>
          </Route>
          <Route path="*" element={<Navigate to="/usage" replace />} />
        </Routes>
      </SessionProvider>
    </BrowserRouter>
  );
}