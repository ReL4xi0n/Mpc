import { SELF, runInDurableObject } from "cloudflare:test";
import { env } from "cloudflare:workers";
import { describe, expect, it } from "vitest";
import type { DeviceObject } from "../src/device";

interface Reg { device_id: string; device_secret: string; api_key: string }
type Frame = { t: string; id: string; [k: string]: unknown };

const BASE = "https://relay.test";
const MiB = 1024 * 1024;

let ipCounter = 0;
async function register(): Promise<Reg> {
  // distinct client IPs so the per-IP registration rate limit never trips
  const r = await SELF.fetch(`${BASE}/v1/devices`, {
    method: "POST",
    headers: { "CF-Connecting-IP": `10.8.0.${++ipCounter}` },
  });
  expect(r.status).toBe(201);
  return (await r.json()) as Reg;
}

function b64(bytes: Uint8Array): string {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}
function unb64(s: string): Uint8Array {
  const bin = atob(s);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}
const utf8 = (s: string) => new TextEncoder().encode(s);

/** A fake Mpc app: holds the agent WebSocket and queues incoming frames. */
class Agent {
  private queue: (Frame | string)[] = [];
  private waiters: ((f: Frame | string) => void)[] = [];
  readonly closed: Promise<CloseEvent>;

  constructor(readonly ws: WebSocket) {
    ws.accept();
    ws.addEventListener("message", (ev) => {
      const raw = typeof ev.data === "string" ? ev.data : "";
      let f: Frame | string = raw;
      try { f = JSON.parse(raw) as Frame; } catch { /* plain text */ }
      const w = this.waiters.shift();
      if (w) w(f); else this.queue.push(f);
    });
    this.closed = new Promise((res) => ws.addEventListener("close", (ev) => res(ev)));
  }

  next(): Promise<Frame | string> {
    const f = this.queue.shift();
    if (f !== undefined) return Promise.resolve(f);
    return new Promise((res) => this.waiters.push(res));
  }

  async frame(): Promise<Frame> {
    const f = await this.next();
    if (typeof f === "string") throw new Error(`unexpected text ${f}`);
    return f;
  }

  /** Reads req + body* + end; returns the req frame, body frames and reassembled body. */
  async request(): Promise<{ req: Frame; bodies: Frame[]; body: Uint8Array }> {
    const req = await this.frame();
    expect(req.t).toBe("req");
    const bodies: Frame[] = [];
    for (;;) {
      const f = await this.frame();
      expect(f.id).toBe(req.id);
      if (f.t === "end") break;
      expect(f.t).toBe("body");
      bodies.push(f);
    }
    const parts = bodies.map((b) => unb64(b.data as string));
    const body = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
    let o = 0;
    for (const p of parts) { body.set(p, o); o += p.length; }
    return { req, bodies, body };
  }

  send(f: object | string) {
    this.ws.send(typeof f === "string" ? f : JSON.stringify(f));
  }
}

async function connect(reg: Reg): Promise<Agent> {
  const r = await SELF.fetch(`${BASE}/v1/devices/${reg.device_id}/connect`, {
    headers: { Upgrade: "websocket", Authorization: `Bearer ${reg.device_secret}` },
  });
  expect(r.status).toBe(101);
  expect(r.webSocket).toBeTruthy();
  return new Agent(r.webSocket!);
}

const aiFetch = (reg: Reg, path: string, init: RequestInit = {}) =>
  SELF.fetch(`${BASE}/d/${reg.device_id}${path}`, {
    ...init,
    headers: { Authorization: `Bearer ${reg.api_key}`, ...(init.headers as Record<string, string> | undefined) },
  });

describe("tunnel", () => {
  it("forwards request and streams response", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const resP = aiFetch(reg, "/mcp?x=1", {
      method: "POST",
      headers: { "Content-Type": "application/json", Cookie: "c=1", "X-Custom": "yes" },
      body: '{"a":1}',
    });
    const { req, body } = await agent.request();
    expect(req.method).toBe("POST");
    expect(req.path).toBe("/mcp?x=1");
    expect(typeof req.id).toBe("string");
    const headers = req.headers as Record<string, string>;
    expect(headers["authorization"]).toBeUndefined();
    expect(headers["cookie"]).toBeUndefined();
    expect(headers["host"]).toBeUndefined();
    expect(headers["content-length"]).toBeUndefined();
    expect(headers["content-type"]).toBe("application/json");
    expect(headers["x-custom"]).toBe("yes");
    expect(new TextDecoder().decode(body)).toBe('{"a":1}');

    agent.send({ t: "head", id: req.id, status: 200, headers: { "content-type": "text/event-stream", "mcp-session-id": "s1", "content-length": "999" } });
    const res = await resP;
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toBe("text/event-stream");
    expect(res.headers.get("mcp-session-id")).toBe("s1");
    expect(res.headers.get("access-control-allow-origin")).toBe("*");
    expect(res.headers.get("access-control-expose-headers")).toBe("Mcp-Session-Id");

    const reader = res.body!.getReader();
    agent.send({ t: "data", id: req.id, data: b64(utf8("event: a\n\n")) });
    const first = await reader.read();
    expect(new TextDecoder().decode(first.value)).toBe("event: a\n\n"); // streamed before done
    agent.send({ t: "data", id: req.id, data: b64(utf8("event: b\n\n")) });
    agent.send({ t: "done", id: req.id });
    let rest = "";
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      rest += new TextDecoder().decode(value);
    }
    expect(rest).toBe("event: b\n\n");
    agent.ws.close();
  });

  it("/k/ path strips the key and keeps the query", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const p1 = SELF.fetch(`${BASE}/k/${reg.api_key}`);
    const r1 = await agent.request();
    expect(r1.req.path).toBe("/");
    expect(r1.req.method).toBe("GET");
    expect(r1.bodies.length).toBe(0);
    expect(JSON.stringify(r1.req)).not.toContain(reg.api_key);
    agent.send({ t: "head", id: r1.req.id, status: 204, headers: {} });
    agent.send({ t: "done", id: r1.req.id });
    expect((await p1).status).toBe(204);

    const p2 = SELF.fetch(`${BASE}/k/${reg.api_key}/api/v1/tools?y=2&z=3`);
    const r2 = await agent.request();
    expect(r2.req.path).toBe("/api/v1/tools?y=2&z=3");
    agent.send({ t: "head", id: r2.req.id, status: 201, headers: { "x-a": "b" } });
    agent.send({ t: "data", id: r2.req.id, data: b64(utf8("ok")) });
    agent.send({ t: "done", id: r2.req.id });
    const res2 = await p2;
    expect(res2.status).toBe(201);
    expect(res2.headers.get("x-a")).toBe("b");
    expect(await res2.text()).toBe("ok");
    agent.ws.close();
  });

  it("chunks 2 MiB body", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const payload = new Uint8Array(2 * MiB + 123);
    for (let i = 0; i < payload.length; i++) payload[i] = (i * 31 + 7) & 0xff;
    const resP = aiFetch(reg, "/upload", { method: "PUT", body: payload });
    const { req, bodies, body } = await agent.request();
    expect(bodies.length).toBeGreaterThanOrEqual(9);
    for (const b of bodies) expect(unb64(b.data as string).length).toBeLessThanOrEqual(262144);
    expect(body.length).toBe(payload.length);
    expect(body).toEqual(payload);
    agent.send({ t: "head", id: req.id, status: 200, headers: {} });
    agent.send({ t: "done", id: req.id });
    expect((await resP).status).toBe(200);
    agent.ws.close();
  }, 20_000);

  it("413 over 10 MiB", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const big = new Uint8Array(10 * MiB + 1);
    const r = await aiFetch(reg, "/upload", { method: "POST", body: big });
    expect(r.status).toBe(413);
    expect(((await r.json()) as { error: string }).error).toBe("payload_too_large");
    expect(r.headers.get("access-control-allow-origin")).toBe("*");

    // chunked (no Content-Length) body is enforced while reading
    const stream = new ReadableStream<Uint8Array>({
      start(c) {
        for (let i = 0; i < 11; i++) c.enqueue(new Uint8Array(MiB));
        c.close();
      },
    });
    const r2 = await aiFetch(reg, "/upload", { method: "POST", body: stream });
    expect(r2.status).toBe(413);

    // exactly 10 MiB is accepted
    const okP = aiFetch(reg, "/upload", { method: "POST", body: new Uint8Array(10 * MiB) });
    const { req, body } = await agent.request();
    expect(body.length).toBe(10 * MiB);
    agent.send({ t: "head", id: req.id, status: 200, headers: {} });
    agent.send({ t: "done", id: req.id });
    expect((await okP).status).toBe(200);
    agent.ws.close();
  });

  it("502 when agent sends error", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const resP = aiFetch(reg, "/mcp", { method: "POST", body: "{}" });
    const { req } = await agent.request();
    agent.send({ t: "error", id: req.id, message: "boom" });
    const res = await resP;
    expect(res.status).toBe(502);
    expect(await res.json()).toEqual({ error: "agent_error", message: "boom" });
    agent.ws.close();
  });

  it("aborts the stream when agent sends error after head", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const resP = aiFetch(reg, "/mcp");
    const { req } = await agent.request();
    agent.send({ t: "head", id: req.id, status: 200, headers: {} });
    const res = await resP;
    agent.send({ t: "data", id: req.id, data: b64(utf8("partial")) });
    agent.send({ t: "error", id: req.id, message: "late" });
    await expect(res.text()).rejects.toThrow();
    agent.ws.close();
  });

  it("502 when socket closes mid-request", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const resP = aiFetch(reg, "/mcp", { method: "POST", body: "{}" });
    await agent.request();
    agent.ws.close(1001, "bye");
    const res = await resP;
    expect(res.status).toBe(502);
    expect(((await res.json()) as { error: string }).error).toBe("agent_error");
  });

  it("second connect replaces first", async () => {
    const reg = await register();
    const first = await connect(reg);
    const pendingP = aiFetch(reg, "/slow");
    await first.request();
    const second = await connect(reg);
    const ev = await first.closed;
    expect(ev.code).toBe(4000);
    expect(ev.reason).toBe("replaced");
    expect((await pendingP).status).toBe(502); // pending request on the old socket fails

    const resP = aiFetch(reg, "/mcp");
    const { req } = await second.request();
    second.send({ t: "head", id: req.id, status: 200, headers: {} });
    second.send({ t: "data", id: req.id, data: b64(utf8("second")) });
    second.send({ t: "done", id: req.id });
    expect(await (await resP).text()).toBe("second");
    second.ws.close();
  });

  it("OPTIONS returns CORS 204 without auth or agent", async () => {
    for (const url of [`${BASE}/d/${"a".repeat(24)}/mcp`, `${BASE}/k/garbage/mcp`]) {
      const r = await SELF.fetch(url, {
        method: "OPTIONS",
        headers: { Origin: "https://claude.ai", "Access-Control-Request-Method": "POST" },
      });
      expect(r.status).toBe(204);
      expect(r.headers.get("access-control-allow-origin")).toBe("*");
      expect(r.headers.get("access-control-allow-headers")).toBe(
        "Authorization, Content-Type, Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID",
      );
      expect(r.headers.get("access-control-expose-headers")).toBe("Mcp-Session-Id");
    }
  });

  it("401 responses on /d/ carry CORS", async () => {
    const r = await SELF.fetch(`${BASE}/d/${"a".repeat(24)}/mcp`);
    expect(r.status).toBe(401);
    expect(r.headers.get("access-control-allow-origin")).toBe("*");
  });

  it("connect requires the device secret and an upgrade", async () => {
    const reg = await register();
    const wrong = await SELF.fetch(`${BASE}/v1/devices/${reg.device_id}/connect`, {
      headers: { Upgrade: "websocket", Authorization: `Bearer ${"0".repeat(64)}` },
    });
    expect(wrong.status).toBe(401);
    expect(await wrong.json()).toEqual({ error: "unauthorized" });
    const apiKeyAsSecret = await SELF.fetch(`${BASE}/v1/devices/${reg.device_id}/connect`, {
      headers: { Upgrade: "websocket", Authorization: `Bearer ${reg.api_key}` },
    });
    expect(apiKeyAsSecret.status).toBe(401);
    const none = await SELF.fetch(`${BASE}/v1/devices/${reg.device_id}/connect`, { headers: { Upgrade: "websocket" } });
    expect(none.status).toBe(401);
    const noUpgrade = await SELF.fetch(`${BASE}/v1/devices/${reg.device_id}/connect`, {
      headers: { Authorization: `Bearer ${reg.device_secret}` },
    });
    expect(noUpgrade.status).toBe(426);
  });

  it("ping gets pong", async () => {
    const reg = await register();
    const agent = await connect(reg);
    agent.send("ping");
    expect(await agent.next()).toBe("pong");
    agent.ws.close();
  });

  /** Pretends the agent socket(s) of reg connected long ago (no ping since). */
  async function ageAgentSockets(reg: Reg, agoMs: number) {
    const stub = env.DEVICE.get(env.DEVICE.idFromName(reg.device_id));
    await runInDurableObject(stub, (_obj: DeviceObject, state) => {
      for (const ws of state.getWebSockets("agent")) {
        const a = ws.deserializeAttachment() as Record<string, unknown>;
        ws.serializeAttachment({ ...a, at: Date.now() - agoMs });
      }
    });
  }

  it("503 and closes a stale agent socket (no ping for too long)", async () => {
    const reg = await register();
    const agent = await connect(reg);
    await ageAgentSockets(reg, 100_000);
    const res = await aiFetch(reg, "/mcp", { method: "POST", body: "{}" });
    expect(res.status).toBe(503);
    expect(((await res.json()) as { error: string }).error).toBe("device_offline");
    const ev = await agent.closed;
    expect(ev.code).toBe(1011);
    expect(ev.reason).toBe("stale");
  });

  it("a recent ping keeps an old connection alive", async () => {
    const reg = await register();
    const agent = await connect(reg);
    await ageAgentSockets(reg, 100_000);
    agent.send("ping");
    expect(await agent.next()).toBe("pong");
    const resP = aiFetch(reg, "/mcp");
    const { req } = await agent.request();
    agent.send({ t: "head", id: req.id, status: 200, headers: {} });
    agent.send({ t: "done", id: req.id });
    expect((await resP).status).toBe(200);
    agent.ws.close();
  });

  it("staleness threshold is injectable", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const stub = env.DEVICE.get(env.DEVICE.idFromName(reg.device_id));
    await runInDurableObject(stub, (obj: DeviceObject) => {
      expect(obj.staleAfterMs).toBe(75_000);
      obj.staleAfterMs = 1_000_000;
    });
    await ageAgentSockets(reg, 100_000); // stale by default, fresh under the raised threshold
    const resP = aiFetch(reg, "/mcp");
    const { req } = await agent.request();
    agent.send({ t: "head", id: req.id, status: 204, headers: {} });
    expect((await resP).status).toBe(204);
    agent.ws.close();
  });

  it("504 when no head arrives in time", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const stub = env.DEVICE.get(env.DEVICE.idFromName(reg.device_id));
    await runInDurableObject(stub, (obj: DeviceObject) => { obj.headTimeoutMs = 50; });
    const resP = aiFetch(reg, "/mcp");
    const { req } = await agent.request();
    const res = await resP;
    expect(res.status).toBe(504);
    expect(((await res.json()) as { error: string }).error).toBe("agent_timeout");
    const cancel = await agent.frame();
    expect(cancel).toEqual({ t: "cancel", id: req.id });
    agent.ws.close();
  });

  it("sends cancel when the AI client cancels the stream", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const resP = aiFetch(reg, "/mcp");
    const { req } = await agent.request();
    agent.send({ t: "head", id: req.id, status: 200, headers: { "content-type": "text/event-stream" } });
    const res = await resP;
    await res.body!.cancel();
    const f = await agent.frame();
    expect(f).toEqual({ t: "cancel", id: req.id });
    agent.ws.close();
  });

  it("sends cancel when the AI client aborts before head", async () => {
    const reg = await register();
    const agent = await connect(reg);
    const ac = new AbortController();
    const resP = aiFetch(reg, "/mcp", { signal: ac.signal });
    const { req } = await agent.request();
    ac.abort();
    await expect(resP).rejects.toThrow();
    const f = await agent.frame();
    expect(f).toEqual({ t: "cancel", id: req.id });
    agent.ws.close();
  });

  it("register and rotate responses are no-store", async () => {
    const r = await SELF.fetch(`${BASE}/v1/devices`, { method: "POST", headers: { "CF-Connecting-IP": "10.9.0.1" } });
    expect(r.status).toBe(201);
    expect(r.headers.get("cache-control")).toBe("no-store");
    const reg = (await r.json()) as Reg;
    const rot = await SELF.fetch(`${BASE}/v1/devices/${reg.device_id}/rotate-key`, {
      method: "POST",
      headers: { Authorization: `Bearer ${reg.device_secret}` },
    });
    expect(rot.status).toBe(200);
    expect(rot.headers.get("cache-control")).toBe("no-store");
  });
});
