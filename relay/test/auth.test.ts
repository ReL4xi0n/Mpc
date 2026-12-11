import { SELF } from "cloudflare:test";
import { env } from "cloudflare:workers";
import { describe, expect, it } from "vitest";

interface Reg { device_id: string; device_secret: string; api_key: string }

async function register(ip = "1.2.3.4"): Promise<Reg> {
  const r = await SELF.fetch("https://relay.test/v1/devices", {
    method: "POST",
    headers: { "CF-Connecting-IP": ip },
  });
  expect(r.status).toBe(201);
  return (await r.json()) as Reg;
}

const bearer = (t: string) => ({ Authorization: `Bearer ${t}` });
const OFFLINE = {
  error: "device_offline",
  message: "The PC is offline: the Mpc app is not running or not connected.",
};

describe("relay auth", () => {
  it("GET / and 404", async () => {
    const r = await SELF.fetch("https://relay.test/");
    expect(r.status).toBe(200);
    expect(await r.text()).toBe("Mpc relay");
    expect((await SELF.fetch("https://relay.test/nope")).status).toBe(404);
  });

  it("registers a device", async () => {
    const reg = await register();
    expect(reg.device_id).toMatch(/^[0-9a-f]{24}$/);
    expect(reg.device_secret).toMatch(/^[0-9a-f]{64}$/);
    expect(reg.api_key).toBe(`mpc_${reg.device_id}_${reg.api_key.slice(-64)}`);
    expect(reg.api_key).toMatch(/^mpc_[0-9a-f]{24}_[0-9a-f]{64}$/);
  });

  it("valid key on /d/ and /k/ gives 503 device_offline", async () => {
    const reg = await register();
    const r = await SELF.fetch(`https://relay.test/d/${reg.device_id}/mcp`, { headers: bearer(reg.api_key) });
    expect(r.status).toBe(503);
    expect(await r.json()).toEqual(OFFLINE);
    const k = await SELF.fetch(`https://relay.test/k/${reg.api_key}/mcp`, { method: "POST", body: "{}" });
    expect(k.status).toBe(503);
    expect(await k.json()).toEqual(OFFLINE);
  });

  it("wrong key, unknown device, missing header -> identical 401", async () => {
    const reg = await register();
    const wrong = `mpc_${reg.device_id}_${"0".repeat(64)}`;
    const unknownId = "f".repeat(24);
    const unknown = `mpc_${unknownId}_${"0".repeat(64)}`;
    const rs = await Promise.all([
      SELF.fetch(`https://relay.test/d/${reg.device_id}/mcp`, { headers: bearer(wrong) }),
      SELF.fetch(`https://relay.test/d/${unknownId}/mcp`, { headers: bearer(unknown) }),
      SELF.fetch(`https://relay.test/d/${reg.device_id}/mcp`),
      SELF.fetch(`https://relay.test/k/${wrong}/mcp`),
      SELF.fetch(`https://relay.test/k/garbage/mcp`),
    ]);
    for (const r of rs) {
      expect(r.status).toBe(401);
      expect(await r.json()).toEqual({ error: "unauthorized" });
    }
  });

  it("key for device A on /d/B -> 401", async () => {
    const a = await register();
    const b = await register();
    const r = await SELF.fetch(`https://relay.test/d/${b.device_id}/mcp`, { headers: bearer(a.api_key) });
    expect(r.status).toBe(401);
    expect(await r.json()).toEqual({ error: "unauthorized" });
  });

  it("rotate-key replaces the api key", async () => {
    const reg = await register();
    const r = await SELF.fetch(`https://relay.test/v1/devices/${reg.device_id}/rotate-key`, {
      method: "POST",
      headers: bearer(reg.device_secret),
    });
    expect(r.status).toBe(200);
    const { api_key } = (await r.json()) as { api_key: string };
    expect(api_key).toMatch(/^mpc_[0-9a-f]{24}_[0-9a-f]{64}$/);
    expect(api_key).not.toBe(reg.api_key);
    const old = await SELF.fetch(`https://relay.test/d/${reg.device_id}/mcp`, { headers: bearer(reg.api_key) });
    expect(old.status).toBe(401);
    const nu = await SELF.fetch(`https://relay.test/d/${reg.device_id}/mcp`, { headers: bearer(api_key) });
    expect(nu.status).toBe(503);
  });

  it("rotate-key with wrong secret or unknown device -> 401", async () => {
    const reg = await register();
    const bad = await SELF.fetch(`https://relay.test/v1/devices/${reg.device_id}/rotate-key`, {
      method: "POST",
      headers: bearer("0".repeat(64)),
    });
    expect(bad.status).toBe(401);
    const none = await SELF.fetch(`https://relay.test/v1/devices/${reg.device_id}/rotate-key`, { method: "POST" });
    expect(none.status).toBe(401);
    const unk = await SELF.fetch(`https://relay.test/v1/devices/${"e".repeat(24)}/rotate-key`, {
      method: "POST",
      headers: bearer(reg.device_secret),
    });
    expect(unk.status).toBe(401);
    // original key still works
    const ok = await SELF.fetch(`https://relay.test/d/${reg.device_id}/mcp`, { headers: bearer(reg.api_key) });
    expect(ok.status).toBe(503);
  });

  it("DO init is one-shot and uninitialised checks are false", async () => {
    const stub = env.DEVICE.get(env.DEVICE.idFromName("a".repeat(24)));
    expect(await stub.checkKey("x")).toBe(false);
    expect(await stub.checkSecret("x")).toBe(false);
    expect(await stub.init("k", "s")).toBe(true);
    expect(await stub.init("k2", "s2")).toBe(false);
    expect(await stub.checkKey("k")).toBe(true);
    expect(await stub.checkSecret("s")).toBe(true);
    expect(await stub.checkKey("s")).toBe(false);
  });
});

describe("register rate limit", () => {
  it("returns 429 when the limiter denies", async () => {
    const original = (env as any).REGISTER_LIMIT;
    (env as any).REGISTER_LIMIT = { limit: async () => ({ success: false }) };
    try {
      const r = await SELF.fetch("https://relay.test/v1/devices", { method: "POST" });
      expect(r.status).toBe(429);
      expect(((await r.json()) as { error: string }).error).toBe("rate_limited");
    } finally {
      (env as any).REGISTER_LIMIT = original;
    }
  });
});
