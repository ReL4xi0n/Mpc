import type { Env as RelayEnv } from "../src/device";

declare global {
  namespace Cloudflare {
    interface Env extends RelayEnv {}
  }
}
