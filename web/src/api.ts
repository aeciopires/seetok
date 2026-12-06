// SPDX-License-Identifier: GPL-3.0-only
// API client of the served UI. The session token arrives in the URL fragment
// (never sent in a request line, logs or Referer), is kept in sessionStorage
// for this tab only, removed from the address bar, and sent as X-Seetok-Token.

import { storageGet, storageSet } from "./dom";

const KEY = "seetok-token";
let token = "";

export class Unauthorized extends Error {}

// takeToken moves "token=..." from the fragment to sessionStorage.
export function takeToken(): void {
  const p = new URLSearchParams(location.hash.slice(1));
  const t = p.get("token");
  if (t) {
    storageSet("session", KEY, t);
    p.delete("token");
    const rest = p.toString();
    history.replaceState(null, "", location.pathname + location.search + (rest ? "#" + rest : ""));
  }
  token = t || storageGet("session", KEY) || "";
}

export const hasToken = (): boolean => token !== "";

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("Accept", "application/json");
  headers.set("X-Seetok-Token", token);
  const res = await fetch(path, { ...init, headers, credentials: "omit", referrerPolicy: "no-referrer" });
  if (res.status === 401) throw new Unauthorized("session token required");
  if (!res.ok) throw Object.assign(new Error("HTTP " + res.status), { status: res.status });
  return (await res.json()) as T;
}

export async function apiStatus(path: string, init: RequestInit = {}): Promise<{ status: number; body: unknown }> {
  const headers = new Headers(init.headers);
  headers.set("X-Seetok-Token", token);
  const res = await fetch(path, { ...init, headers, credentials: "omit", referrerPolicy: "no-referrer" });
  if (res.status === 401) throw new Unauthorized("session token required");
  let body: unknown = null;
  try {
    body = await res.json();
  } catch {
    /* empty body */
  }
  return { status: res.status, body };
}
