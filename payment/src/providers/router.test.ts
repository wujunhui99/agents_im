import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import {
  PaymentProviderUnavailableError,
  PaymentRouter,
  PaymentRouterConfigError,
} from "./router.js";
import type { PaymentProvider, PaymentProviderName } from "./types.js";

function stub(name: PaymentProviderName): PaymentProvider {
  return {
    name,
    async createTopupCheckout() {
      return { checkoutUrl: `https://${name}.test/checkout` };
    },
    async createSubscriptionCheckout() {
      return { checkoutUrl: `https://${name}.test/subscription` };
    },
    verifyAndParseWebhook() {
      return { ok: false, status: 401, error: "unused" };
    },
  };
}

function configDir() {
  return mkdtempSync(join(tmpdir(), "payment-router-"));
}

test("PaymentRouter reads the provider file on every resolve (hot switch, no restart)", () => {
  const dir = configDir();
  try {
    writeFileSync(join(dir, "provider"), "creem\n");
    writeFileSync(join(dir, "strategy"), "single\n");
    const router = new PaymentRouter({
      providers: { creem: stub("creem"), waffo: stub("waffo") },
      configDir: dir,
    });

    const first = router.resolve();
    assert.equal(first.providerName, "creem");
    assert.equal(first.strategy, "single");
    assert.equal(first.source, "configmap");

    writeFileSync(join(dir, "provider"), "waffo\n");
    const second = router.resolve();
    assert.equal(second.providerName, "waffo");
    assert.equal(second.provider.name, "waffo");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("PaymentRouter falls back to env then the safe Waffo default", () => {
  const dir = configDir();
  try {
    const fromEnv = new PaymentRouter({
      providers: { creem: stub("creem"), waffo: stub("waffo") },
      configDir: dir,
      envProvider: "creem",
    });
    assert.equal(fromEnv.resolve().providerName, "creem");
    assert.equal(fromEnv.resolve().source, "env");

    const fallback = new PaymentRouter({
      providers: { creem: stub("creem"), waffo: stub("waffo") },
      configDir: dir,
    });
    assert.equal(fallback.resolve().providerName, "waffo");
    assert.equal(fallback.resolve().source, "default");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("PaymentRouter fails loudly on an unknown provider and unsupported strategy", () => {
  const dir = configDir();
  try {
    writeFileSync(join(dir, "provider"), "paypal\n");
    const router = new PaymentRouter({
      providers: { creem: stub("creem"), waffo: stub("waffo") },
      configDir: dir,
    });
    assert.throws(() => router.resolve(), PaymentRouterConfigError);
    const inspection = router.inspect();
    assert.equal(inspection.available, false);
    assert.match(inspection.error ?? "", /Unsupported payment provider/);

    writeFileSync(join(dir, "provider"), "creem\n");
    writeFileSync(join(dir, "strategy"), "country\n");
    assert.throws(() => router.resolve(), /only "single"/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("PaymentRouter reports a selected provider with no credentials", () => {
  const dir = configDir();
  try {
    writeFileSync(join(dir, "provider"), "creem\n");
    const router = new PaymentRouter({
      providers: { waffo: stub("waffo") },
      configDir: dir,
    });
    assert.throws(() => router.resolve(), PaymentProviderUnavailableError);
    assert.equal(router.inspect().available, false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
