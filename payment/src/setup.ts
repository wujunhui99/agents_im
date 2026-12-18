import { TaxCategory } from "@waffo/pancake-ts";
import { createWaffoClient } from "./client.js";

const { client, storeId } = createWaffoClient();

const result = await client.graphql.query<{
  stores: Array<{ id: string; name: string; status: string }>;
}>({ query: `query { stores { id name status } }` });
console.log("stores", JSON.stringify(result.data?.stores ?? [], null, 2));

if (!storeId) {
  const { store } = await client.stores.create({ name: "Agents IM Test" });
  console.log("created store", store.id, store.name);
  console.log("add WAFFO_STORE_ID=" + store.id + " to .env");
  process.exit(0);
}

const { product } = await client.onetimeProducts.create({
  storeId,
  name: "Agents IM Credit",
  description: "Template product for credit top-ups; the checkout sets the actual amount via priceSnapshot",
  prices: { USD: { amount: "1.00", taxCategory: TaxCategory.DigitalGoods } },
  successUrl: "http://localhost:8787/payment/success",
  metadata: { purpose: "credit_topup" },
});
console.log("product", product.id, product.name);
