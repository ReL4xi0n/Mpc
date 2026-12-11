import { DeviceObject, type Env } from "./device";
import { isDeviceId, newApiKey, newDeviceId, newSecret, parseApiKey, sha256Hex } from "./keys";

export { DeviceObject };

function err(status: number, error: string, message?: string): Response {
  return Response.json(message ? { error, message } : { error }, { status });
}
const unauthorized = () => err(401, "unauthorized");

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
  return Response.json({ device_id: deviceId, device_secret: secret, api_key: apiKey }, { status: 201 });
}

async function rotate(req: Request, env: Env, id: string): Promise<Response> {
  const secret = bearer(req);
  if (!secret || !isDeviceId(id)) return unauthorized();
  const stub = stubFor(env, id);
  if (!(await stub.checkSecret(await sha256Hex(secret)))) return unauthorized();
  const apiKey = newApiKey(id);
  await stub.rotate(await sha256Hex(apiKey));
  return Response.json({ api_key: apiKey });
}

async function handle(req: Request, env: Env): Promise<Response> {
  const url = new URL(req.url);
  const path = url.pathname;

  if (path === "/") return req.method === "GET" ? new Response("Mpc relay") : err(404, "not_found");
  if (path === "/v1/devices") return req.method === "POST" ? register(req, env) : err(404, "not_found");

  let m = /^\/v1\/devices\/([^/]+)\/rotate-key$/.exec(path);
  if (m) return req.method === "POST" ? rotate(req, env, m[1]!) : err(404, "not_found");

  m = /^\/d\/([^/]+)(\/.*)?$/.exec(path);
  if (m) {
    const key = bearer(req);
    const stub = key ? await authorizeKey(env, key, m[1]) : null;
    if (!stub) return unauthorized();
    return stub.forward(req);
  }

  m = /^\/k\/([^/]+)(\/.*)?$/.exec(path);
  if (m) {
    const stub = await authorizeKey(env, m[1]!);
    if (!stub) return unauthorized();
    return stub.forward(req);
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
