const DEVICE_ID_RE = /^[0-9a-f]{24}$/;
const API_KEY_RE = /^mpc_([0-9a-f]{24})_[0-9a-f]{64}$/;

function randomHex(bytes: number): string {
  const buf = new Uint8Array(bytes);
  crypto.getRandomValues(buf);
  return Array.from(buf, (b) => b.toString(16).padStart(2, "0")).join("");
}

export const newDeviceId = (): string => randomHex(12);
export const newSecret = (): string => randomHex(32);
export const newApiKey = (deviceId: string): string => `mpc_${deviceId}_${randomHex(32)}`;
export const isDeviceId = (s: string): boolean => DEVICE_ID_RE.test(s);

export function parseApiKey(key: string): { deviceId: string } | null {
  const m = API_KEY_RE.exec(key);
  return m ? { deviceId: m[1]! } : null;
}

export async function sha256Hex(s: string): Promise<string> {
  const d = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(s));
  return Array.from(new Uint8Array(d), (b) => b.toString(16).padStart(2, "0")).join("");
}
