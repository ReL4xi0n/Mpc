import { DurableObject } from "cloudflare:workers";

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

export class DeviceObject extends DurableObject<Env> {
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

  /**
   * Entry point for an already-authorised AI-facing request (path is the
   * remainder after /d/:id or /k/:key). Task 8 replaces this body with the
   * tunnelling to the connected agent socket.
   */
  async forward(_request: Request): Promise<Response> {
    return Response.json(OFFLINE_BODY, { status: 503 });
  }
}
