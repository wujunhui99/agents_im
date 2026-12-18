import "dotenv/config";
import { Agent, setGlobalDispatcher } from "undici";
import { WaffoPancake } from "@waffo/pancake-ts";

let dispatcherInstalled = false;

/**
 * Waffo credentials are validated lazily so the BFF can still boot and serve
 * Creem when only the Creem secret is mounted. Selecting Waffo without its
 * credentials fails at checkout time with an explicit provider-unavailable
 * error instead of crashing at import time.
 */
export function hasWaffoCredentials(env: NodeJS.ProcessEnv = process.env): boolean {
  return Boolean(env.WAFFO_MERCHANT_ID?.trim() && env.WAFFO_PRIVATE_KEY?.trim());
}

export type WaffoClientBundle = {
  client: WaffoPancake;
  merchantId: string;
  storeId: string;
};

export function createWaffoClient(env: NodeJS.ProcessEnv = process.env): WaffoClientBundle {
  const merchantId = env.WAFFO_MERCHANT_ID?.trim();
  const privateKey = env.WAFFO_PRIVATE_KEY?.trim();
  if (!merchantId || !privateKey) {
    throw new Error("WAFFO_MERCHANT_ID and WAFFO_PRIVATE_KEY are required for the Waffo provider");
  }

  // Keep the TLS connection to api.waffo.ai warm across checkout requests.
  // Waffo runs behind an edge/CDN, so a fresh handshake is a measurable part
  // of the first-session latency.
  if (!dispatcherInstalled) {
    setGlobalDispatcher(new Agent({
      keepAliveTimeout: 90_000,
      keepAliveMaxTimeout: 90_000,
      connections: 16,
    }));
    dispatcherInstalled = true;
  }

  return {
    client: new WaffoPancake({ merchantId, privateKey }),
    merchantId,
    storeId: env.WAFFO_STORE_ID?.trim() || "",
  };
}
