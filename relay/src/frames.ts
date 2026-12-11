/**
 * Tunnel frame protocol shared with the Go agent (see frame-protocol.md).
 * JSON text messages; `data` is base64 of at most CHUNK_MAX raw bytes.
 */

export const CHUNK_MAX = 262144; // 256 KiB raw per body/data frame
export const BODY_LIMIT = 10 * 1024 * 1024; // 10 MiB request body limit

export type RelayFrame =
  | { t: "req"; id: string; method: string; path: string; headers: Record<string, string> }
  | { t: "body"; id: string; data: string }
  | { t: "end"; id: string }
  | { t: "cancel"; id: string };

export type AppFrame =
  | { t: "head"; id: string; status: number; headers: Record<string, unknown> }
  | { t: "data"; id: string; data: string }
  | { t: "done"; id: string }
  | { t: "error"; id: string; message: string };

export function bytesToBase64(bytes: Uint8Array): string {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(s);
}

export function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

/** Splits a body into `body` frames of at most CHUNK_MAX raw bytes. */
export function bodyFrames(id: string, body: Uint8Array): RelayFrame[] {
  const frames: RelayFrame[] = [];
  for (let i = 0; i < body.length; i += CHUNK_MAX) {
    frames.push({ t: "body", id, data: bytesToBase64(body.subarray(i, i + CHUNK_MAX)) });
  }
  return frames;
}

const DROP_REQUEST = new Set(["authorization", "cookie", "host", "connection", "upgrade", "content-length"]);
const DROP_RESPONSE = new Set(["connection", "transfer-encoding", "content-length"]);

/** Request headers forwarded to the app (names lowercased). */
export function forwardRequestHeaders(h: Headers): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [name, value] of h) {
    const n = name.toLowerCase();
    if (DROP_REQUEST.has(n) || n.startsWith("cf-") || n.startsWith("x-forwarded-")) continue;
    out[n] = value;
  }
  return out;
}

/** Response headers taken from a `head` frame; invalid or hop-by-hop entries are dropped. */
export function responseHeaders(raw: Record<string, unknown> | undefined): Headers {
  const out = new Headers();
  if (!raw || typeof raw !== "object") return out;
  for (const [name, value] of Object.entries(raw)) {
    if (DROP_RESPONSE.has(name.toLowerCase())) continue;
    const values = Array.isArray(value) ? value : [value];
    for (const v of values) {
      if (typeof v !== "string") continue;
      try {
        out.append(name, v);
      } catch {
        // invalid header name/value from the app: skip it
      }
    }
  }
  return out;
}

/** Parses an app→relay frame; returns null for anything malformed. */
export function parseAppFrame(raw: string | ArrayBuffer): AppFrame | null {
  if (typeof raw !== "string") return null;
  let f: unknown;
  try {
    f = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!f || typeof f !== "object") return null;
  const o = f as Record<string, unknown>;
  if (typeof o.id !== "string") return null;
  switch (o.t) {
    case "head":
      return typeof o.status === "number"
        ? { t: "head", id: o.id, status: o.status, headers: (o.headers ?? {}) as Record<string, unknown> }
        : null;
    case "data":
      return typeof o.data === "string" ? { t: "data", id: o.id, data: o.data } : null;
    case "done":
      return { t: "done", id: o.id };
    case "error":
      return { t: "error", id: o.id, message: typeof o.message === "string" ? o.message : "agent error" };
    default:
      return null;
  }
}
