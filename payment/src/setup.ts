import { TaxCategory } from "@waffo/pancake-ts";
import { client, storeId } from "./client.js";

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
  name: "Agents IM Credit 10",
  description: "Test credit pack for agents-im payment integration",
  prices: { USD: { amount: "1.00", taxCategory: TaxCategory.DigitalGoods } },
  successUrl: "http://localhost:8787/payment/success",
  metadata: { credit_amount: "10", purpose: "credit_topup" },
});
console.log("product", product.id, product.name);
