import { CONNECT_PATH, DeviceObject, FORWARD_PATH, INTERNAL_ORIGIN, type Env } from "./device";
import { BODY_LIMIT } from "./frames";
import { isDeviceId, newApiKey, newDeviceId, newSecret, parseApiKey, sha256Hex } from "./keys";

export { DeviceObject };

function err(status: number, error: string, message?: string): Response {
  return Response.json(message ? { error, message } : { error }, { status });
}
const unauthorized = () => err(401, "unauthorized");
const tooLarge = () => err(413, "payload_too_large", "Request body exceeds 10 MiB.");

const NO_STORE = { "Cache-Control": "no-store" };

const CORS: Record<string, string> = {
  "Access-Control-Allow-Origin": "*",
  "Access-Control-Allow-Methods": "GET, POST, PUT, PATCH, DELETE, OPTIONS",
  "Access-Control-Allow-Headers": "Authorization, Content-Type, Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID",
  "Access-Control-Expose-Headers": "Mcp-Session-Id",
};

function withCors(res: Response): Response {
  if (res.status === 101) return res;
  const out = new Response(res.body, res);
  for (const [k, v] of Object.entries(CORS)) out.headers.set(k, v);
  return out;
}

function bearer(req: Request): string | null {
  const h = req.headers.get("Authorization");
  if (!h) return null;
  const m = /^Bearer\s+(\S+)\s*$/i.exec(h);
  return m ? m[1]! : null;
}

function stubFor(env: Env, id: string) {
  return env.DEVICE.get(env.DEVICE.idFromName(id));
}

async function authorizeKey(env: Env, key: string, expectedId?: string): Promise<DurableObjectStub<DeviceObject> | null> {
  const parsed = parseApiKey(key);
  if (!parsed) return null;
  if (expectedId !== undefined && parsed.deviceId !== expectedId) return null;
  const stub = stubFor(env, parsed.deviceId);
  return (await stub.checkKey(await sha256Hex(key))) ? stub : null;
}

async function authorizeSecret(env: Env, req: Request, id: string): Promise<DurableObjectStub<DeviceObject> | null> {
  const secret = bearer(req);
  if (!secret || !isDeviceId(id)) return null;
  const stub = stubFor(env, id);
  return (await stub.checkSecret(await sha256Hex(secret))) ? stub : null;
}

async function register(req: Request, env: Env): Promise<Response> {
  if (env.REGISTER_LIMIT) {
    const ip = req.headers.get("CF-Connecting-IP") ?? "unknown";
    const { success } = await env.REGISTER_LIMIT.limit({ key: ip });
    if (!success) return err(429, "rate_limited", "Too many registrations; try again later.");
  }
  const deviceId = newDeviceId();
  const secret = newSecret();
  const apiKey = newApiKey(deviceId);
  const ok = await stubFor(env, deviceId).init(await sha256Hex(apiKey), await sha256Hex(secret));
  if (!ok) return err(500, "internal_error");
  return Response.json(
    { device_id: deviceId, device_secret: secret, api_key: apiKey },
    { status: 201, headers: NO_STORE },
  );
}

async function rotate(req: Request, env: Env, id: string): Promise<Response> {
  const stub = await authorizeSecret(env, req, id);
  if (!stub) return unauthorized();
  const apiKey = newApiKey(id);
  await stub.rotate(await sha256Hex(apiKey));
  return Response.json({ api_key: apiKey }, { headers: NO_STORE });
}

async function connect(req: Request, env: Env, id: string): Promise<Response> {
  const stub = await authorizeSecret(env, req, id);
  if (!stub) return unauthorized();
  if (req.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
    return err(426, "upgrade_required", "Expected a WebSocket upgrade.");
  }
  return stub.fetch(`${INTERNAL_ORIGIN}${CONNECT_PATH}`, { headers: { Upgrade: "websocket" } });
}

/** Reads the request body, enforcing BODY_LIMIT; null means too large. */
async function readBody(req: Request): Promise<Uint8Array | null> {
  const declared = req.headers.get("Content-Length");
  if (declared !== null && Number(declared) > BODY_LIMIT) return null;
  if (!req.body) return new Uint8Array(0);
  const reader = req.body.getReader();
  const parts: Uint8Array[] = [];
  let size = 0;
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > BODY_LIMIT) {
      await reader.cancel().catch(() => {});
      return null;
    }
    parts.push(value);
  }
  const out = new Uint8Array(size);
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.byteLength;
  }
  return out;
}

/** Tunnels an authorised AI request; `rest` is the path after /d/:id or /k/:key. */
async function tunnel(req: Request, stub: DurableObjectStub<DeviceObject>, rest: string | undefined, search: string): Promise<Response> {
  const body = await readBody(req);
  if (!body) return tooLarge();
  const target = new URL(`${INTERNAL_ORIGIN}${FORWARD_PATH}`);
  target.searchParams.set("m", req.method);
  target.searchParams.set("p", (rest || "/") + search);
  const headers = new Headers(req.headers);
  headers.delete("Content-Length");
  return stub.fetch(target.toString(), { method: "POST", headers, body, signal: req.signal });
}

async function handle(req: Request, env: Env): Promise<Response> {
  const url = new URL(req.url);
  const path = url.pathname;

  if (path === "/") return req.method === "GET" ? new Response("Mpc relay") : err(404, "not_found");
  if (path === "/v1/devices") return req.method === "POST" ? register(req, env) : err(404, "not_found");

  let m = /^\/v1\/devices\/([^/]+)\/rotate-key$/.exec(path);
  if (m) return req.method === "POST" ? rotate(req, env, m[1]!) : err(404, "not_found");

  m = /^\/v1\/devices\/([^/]+)\/connect$/.exec(path);
  if (m) return req.method === "GET" ? connect(req, env, m[1]!) : err(404, "not_found");

  m = /^\/d\/([^/]+)(\/.*)?$/.exec(path);
  if (m) {
    if (req.method === "OPTIONS") return withCors(new Response(null, { status: 204 }));
    const key = bearer(req);
    const stub = key ? await authorizeKey(env, key, m[1]) : null;
    if (!stub) return withCors(unauthorized());
    return withCors(await tunnel(req, stub, m[2], url.search));
  }

  m = /^\/k\/([^/]+)(\/.*)?$/.exec(path);
  if (m) {
    if (req.method === "OPTIONS") return withCors(new Response(null, { status: 204 }));
    const stub = await authorizeKey(env, m[1]!);
    if (!stub) return withCors(unauthorized());
    return withCors(await tunnel(req, stub, m[2], url.search));
  }

  return err(404, "not_found");
}

export default {
  async fetch(req: Request, env: Env): Promise<Response> {
    try {
      return await handle(req, env);
    } catch {
      return err(500, "internal_error");
    }
  },
} satisfies ExportedHandler<Env>;
