import type { components } from "./schema";

export type Me = components["schemas"]["Me"];
export type UsageBucket = components["schemas"]["UsageBucket"];
export type UsageResponse = components["schemas"]["UsageResponse"];
export type InvoiceSummary = components["schemas"]["InvoiceSummary"];
export type InvoiceDetail = components["schemas"]["InvoiceDetail"];
export type InvoiceList = components["schemas"]["InvoiceList"];
export type ApiKeyInfo = components["schemas"]["ApiKeyInfo"];
export type KeyList = components["schemas"]["KeyList"];
export type RotateResult = components["schemas"]["RotateResult"];

export const API_URL = (import.meta.env.VITE_API_URL ?? "http://localhost:8091").replace(/\/+$/, "");

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

async function call(key: string, path: string, init: { method?: string; body?: unknown } = {}): Promise<Response> {
  const headers = new Headers({ Authorization: `Bearer ${key}` });
  let body: string | undefined;
  if (init.body !== undefined) {
    headers.set("Content-Type", "application/json");
    body = JSON.stringify(init.body);
  }
  const res = await fetch(API_URL + path, { method: init.method ?? "GET", headers, body });
  if (!res.ok) {
    const text = (await res.text()).trim(); // the API reports errors as plain text
    throw new ApiError(res.status, text || res.statusText);
  }
  return res;
}

async function json<T>(key: string, path: string, init?: { method?: string; body?: unknown }): Promise<T> {
  return (await call(key, path, init)).json() as Promise<T>;
}

export const getMe = (key: string) => json<Me>(key, "/v1/me");

export function getUsage(key: string, from: Date, to: Date) {
  const q = new URLSearchParams({ from: from.toISOString(), to: to.toISOString() });
  return json<UsageResponse>(key, `/v1/usage?${q}`);
}

export const listInvoices = (key: string) => json<InvoiceList>(key, "/v1/invoices");

export const getInvoice = (key: string, id: string) =>
  json<InvoiceDetail>(key, `/v1/invoices/${encodeURIComponent(id)}`);

// The PDF needs the Authorization header, so a plain <a href> cannot be used: fetch it as a blob.
export async function downloadInvoicePdf(key: string, id: string): Promise<Blob> {
  return (await call(key, `/v1/invoices/${encodeURIComponent(id)}/pdf`)).blob();
}

export const listKeys = (key: string) => json<KeyList>(key, "/v1/keys");

export const rotateKey = (key: string, revokeOld: boolean) =>
  json<RotateResult>(key, "/v1/keys/rotate", { method: "POST", body: { revoke_old: revokeOld } });

export async function revokeKey(key: string, id: string): Promise<void> {
  await call(key, `/v1/keys/${encodeURIComponent(id)}`, { method: "DELETE" });
}