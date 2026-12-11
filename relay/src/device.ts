import { DurableObject } from "cloudflare:workers";
import {
  base64ToBytes,
  bodyFrames,
  forwardRequestHeaders,
  parseAppFrame,
  responseHeaders,
  type RelayFrame,
} from "./frames";

export interface Env {
  DEVICE: DurableObjectNamespace<DeviceObject>;
  REGISTER_LIMIT?: { limit(opts: { key: string }): Promise<{ success: boolean }> };
}

const enc = new TextEncoder();

/** Constant-time equality of two strings (hex hashes of equal length). */
async function safeEqual(a: string | undefined, b: string): Promise<boolean> {
  if (a === undefined) return false;
  const x = enc.encode(a);
  const y = enc.encode(b);
  if (x.byteLength !== y.byteLength) return false;
  return crypto.subtle.timingSafeEqual(x, y);
}

export const OFFLINE_BODY = {
  error: "device_offline",
  message: "The PC is offline: the Mpc app is not running or not connected.",
};

/**
 * Internal URLs the Worker uses to reach the DO's fetch handler. A Durable
 * Object is only reachable through its namespace binding, so these URLs can
 * only ever be produced by the Worker (never by a public client).
 */
export const INTERNAL_ORIGIN = "https://device.internal";
export const CONNECT_PATH = "/__mpc/connect";
export const FORWARD_PATH = "/__mpc/forward"; // ?m=<method>&p=<path+query>

/** Head timeout: how long to wait for the app's `head` frame. */
export const HEAD_TIMEOUT_MS = 630_000;

/**
 * An agent socket with no sign of life (connect, `ping`, or any frame) for this long is
 * treated as dead: 2.5 × the app's 30 s ping interval. After PC sleep or a silent network
 * loss the socket still looks OPEN; without this check requests would wait for the head
 * timeout instead of failing fast with 503 device_offline.
 */
export const STALE_AFTER_MS = 75_000;

const AGENT_TAG = "agent";

function jsonError(status: number, error: string, message: string): Response {
  return Response.json({ error, message }, { status });
}

/** One in-flight AI request. Lives only in memory (lost on hibernation, by design). */
interface Pending {
  conn: string; // connection id of the agent socket that owns this request
  ws: WebSocket;
  resolve: (r: Response) => void;
  timer?: ReturnType<typeof setTimeout>;
  /** undefined until `head` arrives; then the body controller (null for 204/205/304). */
  stream?: ReadableStreamDefaultController<Uint8Array> | null;
  cleanup: () => void;
}

const NULL_BODY_STATUS = new Set([204, 205, 304]);

export class DeviceObject extends DurableObject<Env> {
  /** Overridable in tests. */
  headTimeoutMs = HEAD_TIMEOUT_MS;
  /** Overridable in tests. */
  staleAfterMs = STALE_AFTER_MS;
  private pending = new Map<string, Pending>();
  /** Last frame (other than the auto-answered ping) per connection id; memory only. */
  private lastFrameAt = new Map<string, number>();

  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    this.ctx.setWebSocketAutoResponse(new WebSocketRequestResponsePair("ping", "pong"));
  }

  /** Register the device. Returns false if already initialised. */
  async init(apiKeyHash: string, secretHash: string): Promise<boolean> {
    if ((await this.ctx.storage.get("secretHash")) !== undefined) return false;
    await this.ctx.storage.put({ apiKeyHash, secretHash });
    return true;
  }

  async checkKey(apiKeyHash: string): Promise<boolean> {
    return safeEqual(await this.ctx.storage.get<string>("apiKeyHash"), apiKeyHash);
  }

  async checkSecret(secretHash: string): Promise<boolean> {
    return safeEqual(await this.ctx.storage.get<string>("secretHash"), secretHash);
  }

  async rotate(newApiKeyHash: string): Promise<void> {
    await this.ctx.storage.put("apiKeyHash", newApiKeyHash);
  }

  /** Only called by the Worker, after it has authenticated the caller. */
  async fetch(request: Request): Promise<Response> {
    const url = new URL(request.url);
    if (url.pathname === CONNECT_PATH) return this.acceptAgent(request);
    if (url.pathname === FORWARD_PATH) {
      return this.tunnelRequest(request, url.searchParams.get("m") ?? "GET", url.searchParams.get("p") ?? "/");
    }
    return Response.json({ error: "not_found" }, { status: 404 });
  }

  // ---- agent side -------------------------------------------------------

  private acceptAgent(request: Request): Response {
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return jsonError(426, "upgrade_required", "Expected a WebSocket upgrade.");
    }
    for (const old of this.ctx.getWebSockets(AGENT_TAG)) {
      this.failConnection(connOf(old), "The Mpc app connection was replaced.");
      try {
        old.close(4000, "replaced");
      } catch {
        // already closing
      }
    }
    const pair = new WebSocketPair();
    const server = pair[1];
    this.ctx.acceptWebSocket(server, [AGENT_TAG]);
    server.serializeAttachment({ conn: crypto.randomUUID(), at: Date.now() } satisfies Attachment);
    return new Response(null, { status: 101, webSocket: pair[0] });
  }

  async webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): Promise<void> {
    this.lastFrameAt.set(connOf(ws), Date.now());
    const f = parseAppFrame(message);
    if (!f) return;
    const p = this.pending.get(f.id);
    if (!p || p.conn !== connOf(ws)) return;

    switch (f.t) {
      case "head": {
        if (p.stream !== undefined) return; // duplicate head
        clearTimeout(p.timer);
        if (!Number.isInteger(f.status) || f.status < 200 || f.status > 599) {
          this.finish(f.id, p);
          p.resolve(jsonError(502, "agent_error", "The Mpc app sent an invalid status."));
          this.sendCancel(p.ws, f.id);
          return;
        }
        const headers = responseHeaders(f.headers);
        if (NULL_BODY_STATUS.has(f.status)) {
          // no body allowed: complete now; any later data/done for this id is ignored
          this.finish(f.id, p);
          p.stream = null;
          p.resolve(new Response(null, { status: f.status, headers }));
          return;
        }
        const body = new ReadableStream<Uint8Array>({
          start: (c) => {
            p.stream = c;
          },
          cancel: () => {
            // the AI client went away
            if (this.pending.get(f.id) === p) {
              this.finish(f.id, p);
              this.sendCancel(p.ws, f.id);
            }
          },
        });
        p.resolve(new Response(body, { status: f.status, headers }));
        return;
      }
      case "data": {
        if (!p.stream) return; // data before head: protocol violation, dropped
        let bytes: Uint8Array;
        try {
          bytes = base64ToBytes(f.data);
        } catch {
          return;
        }
        try {
          p.stream.enqueue(bytes);
        } catch {
          // stream already closed/cancelled
        }
        return;
      }
      case "done": {
        this.finish(f.id, p);
        if (p.stream === undefined) {
          p.resolve(jsonError(502, "agent_error", "The Mpc app ended the response without a head."));
        } else if (p.stream) {
          try {
            p.stream.close();
          } catch {
            // already cancelled
          }
        }
        return;
      }
      case "error": {
        this.finish(f.id, p);
        this.abort(p, f.message);
        return;
      }
    }
  }

  async webSocketClose(ws: WebSocket, code: number, reason: string): Promise<void> {
    this.lastFrameAt.delete(connOf(ws));
    this.failConnection(connOf(ws), "The Mpc app disconnected before responding.");
    try {
      ws.close(code === 1005 || code === 1006 ? 1000 : code, reason);
    } catch {
      // already closed
    }
  }

  async webSocketError(ws: WebSocket): Promise<void> {
    this.lastFrameAt.delete(connOf(ws));
    this.failConnection(connOf(ws), "The Mpc app connection failed.");
  }

  /** Newest sign of life of an agent socket (ms since epoch). */
  private lastSeen(ws: WebSocket): number {
    const a = attachmentOf(ws);
    return Math.max(
      this.ctx.getWebSocketAutoResponseTimestamp(ws)?.getTime() ?? 0,
      a?.at ?? 0,
      this.lastFrameAt.get(a?.conn ?? "") ?? 0,
    );
  }

  /** The open, live agent socket, if any. A stale one is closed (1011 "stale") on the way. */
  private liveAgent(): WebSocket | undefined {
    const now = Date.now();
    for (const ws of this.ctx.getWebSockets(AGENT_TAG)) {
      if (ws.readyState !== WebSocket.OPEN) continue;
      if (now - this.lastSeen(ws) <= this.staleAfterMs) return ws;
      const conn = connOf(ws);
      this.lastFrameAt.delete(conn);
      this.failConnection(conn, "The Mpc app connection went silent.");
      try {
        ws.close(1011, "stale");
      } catch {
        // already closing
      }
    }
    return undefined;
  }

  // ---- AI side ----------------------------------------------------------

  private async tunnelRequest(request: Request, method: string, path: string): Promise<Response> {
    const ws = this.liveAgent();
    if (!ws) return Response.json(OFFLINE_BODY, { status: 503 });

    const body = new Uint8Array(await request.arrayBuffer());
    if (request.signal?.aborted) return jsonError(502, "agent_error", "The client went away.");
    const id = crypto.randomUUID();
    const frames: RelayFrame[] = [
      { t: "req", id, method, path, headers: forwardRequestHeaders(request.headers) },
      ...bodyFrames(id, body),
      { t: "end", id },
    ];

    return new Promise<Response>((resolve) => {
      const signal = request.signal;
      const onAbort = () => {
        if (this.pending.get(id) !== p) return;
        this.finish(id, p);
        this.sendCancel(ws, id);
        this.abort(p, "The client went away.");
      };
      const p: Pending = {
        conn: connOf(ws),
        ws,
        resolve,
        cleanup: () => signal?.removeEventListener("abort", onAbort),
      };
      this.pending.set(id, p);
      signal?.addEventListener("abort", onAbort);
      p.timer = setTimeout(() => {
        if (this.pending.get(id) !== p || p.stream !== undefined) return;
        this.finish(id, p);
        this.sendCancel(ws, id);
        resolve(jsonError(504, "agent_timeout", "The PC did not respond in time."));
      }, this.headTimeoutMs);

      try {
        for (const f of frames) ws.send(JSON.stringify(f));
      } catch {
        this.finish(id, p);
        resolve(jsonError(502, "agent_error", "Could not reach the Mpc app."));
      }
    });
  }

  /** Removes a pending entry and its timer/listeners. */
  private finish(id: string, p: Pending): void {
    clearTimeout(p.timer);
    p.cleanup();
    this.pending.delete(id);
  }

  /** Fails a (removed) request: 502 before head, stream error after head. */
  private abort(p: Pending, message: string): void {
    if (p.stream === undefined) {
      p.resolve(jsonError(502, "agent_error", message));
    } else if (p.stream) {
      try {
        // fixed text: the runtime may log stream errors, so never include app-supplied content
        p.stream.error(new Error("tunnel stream aborted"));
      } catch {
        // already closed
      }
    }
  }

  private failConnection(conn: string, message: string): void {
    for (const [id, p] of this.pending) {
      if (p.conn !== conn) continue;
      this.finish(id, p);
      this.abort(p, message);
    }
  }

  private sendCancel(ws: WebSocket, id: string): void {
    try {
      ws.send(JSON.stringify({ t: "cancel", id } satisfies RelayFrame));
    } catch {
      // socket gone; nothing to cancel
    }
  }
}

/** Per-socket data that survives hibernation. `at`: connect time (ms since epoch). */
interface Attachment {
  conn: string;
  at: number;
}

function attachmentOf(ws: WebSocket): Partial<Attachment> | null {
  return ws.deserializeAttachment() as Partial<Attachment> | null;
}

function connOf(ws: WebSocket): string {
  return attachmentOf(ws)?.conn ?? "";
}
