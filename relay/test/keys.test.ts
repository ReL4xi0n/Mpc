import { describe, expect, it } from "vitest";
import { isDeviceId, newApiKey, newDeviceId, newSecret, parseApiKey, sha256Hex } from "../src/keys";

describe("keys", () => {
  it("formats match the global constraints", () => {
    const id = newDeviceId();
    expect(id).toMatch(/^[0-9a-f]{24}$/);
    expect(newSecret()).toMatch(/^[0-9a-f]{64}$/);
    expect(newApiKey(id)).toMatch(/^mpc_[0-9a-f]{24}_[0-9a-f]{64}$/);
    expect(isDeviceId(id)).toBe(true);
    expect(isDeviceId("xyz")).toBe(false);
    expect(isDeviceId(id.toUpperCase())).toBe(false);
  });
  it("generates distinct values", () => {
    expect(newSecret()).not.toBe(newSecret());
  });
  it("parseApiKey roundtrips and rejects malformed keys", () => {
    const id = newDeviceId();
    expect(parseApiKey(newApiKey(id))).toEqual({ deviceId: id });
    const good = newApiKey(id);
    expect(parseApiKey("xpc" + good.slice(3))).toBeNull();
    expect(parseApiKey(good.slice(0, -1))).toBeNull();
    expect(parseApiKey(good + "0")).toBeNull();
    expect(parseApiKey(good.toUpperCase())).toBeNull();
    expect(parseApiKey("")).toBeNull();
  });
  it("sha256Hex is correct", async () => {
    expect(await sha256Hex("abc")).toBe("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad");
  });
});
