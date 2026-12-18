import "dotenv/config";
import { pathToFileURL } from "node:url";
import { createPaymentApp, createCreditGranter } from "./app.js";
import { createWaffoClient, hasWaffoCredentials } from "./client.js";
import {
  creditPointsPerUsdFromEnv,
  maxTopUpUsdFromEnv,
} from "./amount.js";
import { CreemPaymentProvider } from "./providers/creem.js";
import { PaymentRouter } from "./providers/router.js";
import { WaffoPaymentProvider, type WaffoCheckoutClient } from "./providers/waffo.js";
import type {
  PaymentProvider,
  PaymentProviderName,
  SubscriptionPlanId,
} from "./providers/types.js";

export const DEFAULT_WAFFO_PRODUCT_ID = "PROD_25HcDbzbecEpeF9vAC8aaU";
export const DEFAULT_WAFFO_SUBSCRIPTION_PRODUCTS: Record<SubscriptionPlanId, string> = {
  starter: "PROD_5suiuBQBrDV9c2GV2AkCAs",
  pro: "PROD_3LC05KYOjPZfAf52av9Q0a",
};

/**
 * Builds the providers that are actually configured in this process. Missing
 * credentials make only that provider unavailable; switching the router to it
 * then returns an explicit 503 instead of taking down the BFF.
 */
export function buildPaymentProviders(env: NodeJS.ProcessEnv): {
  providers: Partial<Record<PaymentProviderName, PaymentProvider>>;
  waffoStoreId: string;
  webhookEnv: "test" | "prod";
} {
  const providers: Partial<Record<PaymentProviderName, PaymentProvider>> = {};
  const waffoStoreId = env.WAFFO_STORE_ID?.trim() || "";
  const webhookEnv = env.WAFFO_WEBHOOK_ENV === "prod" ? "prod" : "test";

  if (hasWaffoCredentials(env)) {
    const bundle = createWaffoClient(env);
    providers.waffo = new WaffoPaymentProvider({
      client: bundle.client as unknown as WaffoCheckoutClient,
      storeId: bundle.storeId,
      productId: env.WAFFO_PRODUCT_ID?.trim() || DEFAULT_WAFFO_PRODUCT_ID,
      subscriptionProductIds: {
        starter:
          env.WAFFO_SUBSCRIPTION_STARTER_ID?.trim() || DEFAULT_WAFFO_SUBSCRIPTION_PRODUCTS.starter,
        pro: env.WAFFO_SUBSCRIPTION_PRO_ID?.trim() || DEFAULT_WAFFO_SUBSCRIPTION_PRODUCTS.pro,
      },
      webhookEnv,
    });
  }

  if (env.CREEM_API_KEY?.trim()) {
    providers.creem = new CreemPaymentProvider({
      apiKey: env.CREEM_API_KEY.trim(),
      webhookSecret: env.CREEM_WEBHOOK_SECRET?.trim() || "",
      productId: env.CREEM_PRODUCT_ID?.trim() || "",
      subscriptionProductIds: {
        starter: env.CREEM_SUBSCRIPTION_STARTER_ID?.trim() || "",
        pro: env.CREEM_SUBSCRIPTION_PRO_ID?.trim() || "",
      },
      apiBaseUrl: env.CREEM_API_BASE_URL?.trim() || undefined,
    });
  }

  return { providers, waffoStoreId, webhookEnv };
}

export function buildPaymentRuntime(env: NodeJS.ProcessEnv = process.env) {
  const { providers, waffoStoreId, webhookEnv } = buildPaymentProviders(env);
  const router = new PaymentRouter({
    providers,
    configDir: env.PAYMENT_ROUTER_CONFIG_DIR?.trim() || "/config/payment-router",
    envProvider: env.PAYMENT_PROVIDER,
    defaultProvider: "waffo",
  });
  const creditPointsPerUsd = creditPointsPerUsdFromEnv(env.CREDIT_POINTS_PER_USD);
  const maxTopupUsd = maxTopUpUsdFromEnv(env.MAX_TOPUP_USD);
  const creditAdminUrl = env.CREDIT_ADMIN_URL?.trim() || "http://127.0.0.1:18092";
  const app = createPaymentApp({
    dataDir: env.DATA_DIR?.trim() || "./data",
    corsOrigins: (env.CORS_ORIGIN || "http://localhost:5173")
      .split(",")
      .map((value) => value.trim())
      .filter(Boolean),
    successUrls: {
      uat: env.SUCCESS_URL_UAT?.trim() || "https://uat.agtim.xyz/me/credit",
      prod: env.SUCCESS_URL_PROD?.trim() || "https://agtim.xyz/me/credit",
    },
    router,
    creditPointsPerUsd,
    maxTopupUsd,
    checkoutExpiresSeconds: Number(env.CHECKOUT_EXPIRES_SECONDS || 7200),
    grantCredit: createCreditGranter({
      url: creditAdminUrl,
      urlUat: env.CREDIT_ADMIN_URL_UAT?.trim() || creditAdminUrl,
      token: env.CREDIT_ADMIN_TOKEN || "",
      pointsPerUsd: creditPointsPerUsd,
    }),
    waffoStoreId,
    webhookEnv,
  });
  return { app, router, providers };
}

const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain) {
  const runtime = buildPaymentRuntime(process.env);
  const port = Number(process.env.PORT || 8787);
  const inspection = runtime.router.inspect();
  runtime.app.listen(port, () => {
    console.log(
      `payment-bff listening on :${port} provider=${inspection.provider || "invalid"} strategy=${inspection.strategy || "invalid"} source=${inspection.source} env=${process.env.WAFFO_WEBHOOK_ENV || "test"}`,
    );
  });
}
