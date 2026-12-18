import { createWaffoClient } from "./client.js";

const { client, storeId } = createWaffoClient();
const url = process.argv[2];
if (!url) throw new Error("usage: tsx src/register-webhook.ts <url>");
const result = await client.webhooks.add({
  storeId,
  channel: "http",
  url,
  events: ["order.completed"],
  testMode: true,
});
console.log(JSON.stringify(result.webhook, null, 2));
