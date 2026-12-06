import "dotenv/config";
import { WaffoPancake } from "@waffo/pancake-ts";

export const merchantId = process.env.WAFFO_MERCHANT_ID;
export const privateKey = process.env.WAFFO_PRIVATE_KEY;
export const storeId = process.env.WAFFO_STORE_ID || "";

if (!merchantId || !privateKey) {
  throw new Error("WAFFO_MERCHANT_ID and WAFFO_PRIVATE_KEY are required");
}

export const client = new WaffoPancake({ merchantId, privateKey });
