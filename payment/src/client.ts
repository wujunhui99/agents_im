import "dotenv/config";
import { Agent, setGlobalDispatcher } from "undici";
import { WaffoPancake } from "@waffo/pancake-ts";

export const merchantId = process.env.WAFFO_MERCHANT_ID;
export const privateKey = process.env.WAFFO_PRIVATE_KEY;
export const storeId = process.env.WAFFO_STORE_ID || "";

if (!merchantId || !privateKey) {
  throw new Error("WAFFO_MERCHANT_ID and WAFFO_PRIVATE_KEY are required");
}

// Keep the TLS connection to api.waffo.ai warm across checkout requests.
// Waffo runs behind an edge/CDN, so a fresh handshake is a measurable part of
// the first-session latency.
setGlobalDispatcher(new Agent({
  keepAliveTimeout: 90_000,
  keepAliveMaxTimeout: 90_000,
  connections: 16,
}));

export const client = new WaffoPancake({ merchantId, privateKey });
