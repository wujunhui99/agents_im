import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  TOPUP_MAX_USD,
  addMonthsUtc,
  maxTopUpUsdFromEnv,
  creditPointsPerUsdFromEnv,
  parseTopUpAmountUsd,
  resolveTopUpAmount,
  topUpExpiresAt,
} from "./amount.js";

describe("parseTopUpAmountUsd", () => {
  it("turns whole-dollar input into a canonical USD amount and points", () => {
    assert.deepEqual(parseTopUpAmountUsd("5"), {
      ok: true,
      value: { cents: 500, amountUsd: "5.00", points: 1_000 },
    });
    assert.deepEqual(parseTopUpAmountUsd(1), {
      ok: true,
      value: { cents: 100, amountUsd: "1.00", points: 200 },
    });
    assert.deepEqual(parseTopUpAmountUsd("100"), {
      ok: true,
      value: { cents: 10_000, amountUsd: "100.00", points: 20_000 },
    });
  });

  it("keeps cents exact for amounts with one or two decimals", () => {
    assert.deepEqual(parseTopUpAmountUsd("19.9"), {
      ok: true,
      value: { cents: 1990, amountUsd: "19.90", points: 3_980 },
    });
    assert.deepEqual(parseTopUpAmountUsd("19.99"), {
      ok: true,
      value: { cents: 1999, amountUsd: "19.99", points: 3_998 },
    });
  });

  it("accepts the documented min and max", () => {
    assert.equal(parseTopUpAmountUsd("1").ok, true);
    assert.equal(parseTopUpAmountUsd(String(TOPUP_MAX_USD)).ok, true);
  });

  it("rejects amounts below the minimum and above the maximum", () => {
    assert.deepEqual(parseTopUpAmountUsd("0"), { ok: false, reason: "min" });
    assert.deepEqual(parseTopUpAmountUsd("0.99"), { ok: false, reason: "min" });
    assert.deepEqual(parseTopUpAmountUsd("500.01"), { ok: false, reason: "max" });
    assert.deepEqual(parseTopUpAmountUsd("999999"), { ok: false, reason: "max" });
  });

  it("treats a trailing decimal point as a whole-dollar amount", () => {
    assert.deepEqual(parseTopUpAmountUsd("1."), {
      ok: true,
      value: { cents: 100, amountUsd: "1.00", points: 200 },
    });
  });

  it("rejects more than two decimals", () => {
    assert.deepEqual(parseTopUpAmountUsd("1.234"), { ok: false, reason: "precision" });
  });

  it("rejects missing, non-numeric, signed and exponent input", () => {
    assert.deepEqual(parseTopUpAmountUsd(""), { ok: false, reason: "required" });
    assert.deepEqual(parseTopUpAmountUsd("   "), { ok: false, reason: "required" });
    assert.deepEqual(parseTopUpAmountUsd(undefined), { ok: false, reason: "required" });
    assert.deepEqual(parseTopUpAmountUsd(null), { ok: false, reason: "required" });
    assert.deepEqual(parseTopUpAmountUsd("abc"), { ok: false, reason: "format" });
    assert.deepEqual(parseTopUpAmountUsd("-5"), { ok: false, reason: "format" });
    assert.deepEqual(parseTopUpAmountUsd("1e3"), { ok: false, reason: "format" });
    assert.deepEqual(parseTopUpAmountUsd("1,000"), { ok: false, reason: "format" });
  });

  it("honours a configured maximum", () => {
    assert.deepEqual(parseTopUpAmountUsd("101", { maxUsd: 100 }), { ok: false, reason: "max" });
    assert.deepEqual(parseTopUpAmountUsd("100", { maxUsd: 100 }), {
      ok: true,
      value: { cents: 10_000, amountUsd: "100.00", points: 20_000 },
    });
  });
});

describe("resolveTopUpAmount", () => {
  it("prefers amount_usd", () => {
    const result = resolveTopUpAmount({ amount_usd: "5", credit_amount: "999" });
    assert.deepEqual(result, {
      ok: true,
      value: { cents: 500, amountUsd: "5.00", points: 1_000 },
    });
  });

  it("accepts the legacy credit_amount in points for an old browser tab", () => {
    const result = resolveTopUpAmount({ credit_amount: "100" });
    assert.deepEqual(result, {
      ok: true,
      value: { cents: 100, amountUsd: "1.00", points: 200 },
    });
  });

  it("rejects a legacy credit_amount that is not a whole-dollar amount", () => {
    assert.deepEqual(resolveTopUpAmount({ credit_amount: "105" }), {
      ok: false,
      reason: "precision",
    });
    assert.deepEqual(resolveTopUpAmount({ credit_amount: "abc" }), {
      ok: false,
      reason: "format",
    });
  });

  it("requires an amount instead of silently defaulting to $1", () => {
    assert.deepEqual(resolveTopUpAmount({}), { ok: false, reason: "required" });
  });
});

describe("expiry", () => {
  it("clamps the day when the target month is shorter", () => {
    const jan31 = new Date("2026-01-31T08:00:00.000Z");
    assert.equal(addMonthsUtc(jan31, 1).toISOString(), "2026-02-28T08:00:00.000Z");
  });

  it("adds 36 calendar months for a direct top-up", () => {
    const now = new Date("2026-12-06T00:00:00.000Z");
    assert.equal(topUpExpiresAt(now), "2029-12-06T00:00:00.000Z");
  });
});

describe("maxTopUpUsdFromEnv", () => {
  it("falls back to the default for an unset or invalid value", () => {
    assert.equal(maxTopUpUsdFromEnv(undefined), TOPUP_MAX_USD);
    assert.equal(maxTopUpUsdFromEnv(""), TOPUP_MAX_USD);
    assert.equal(maxTopUpUsdFromEnv("abc"), TOPUP_MAX_USD);
    assert.equal(maxTopUpUsdFromEnv("0"), TOPUP_MAX_USD);
    assert.equal(maxTopUpUsdFromEnv("-5"), TOPUP_MAX_USD);
  });

  it("reads a positive configured maximum", () => {
    assert.equal(maxTopUpUsdFromEnv("1000"), 1000);
    assert.equal(maxTopUpUsdFromEnv("250.50"), 250.5);
  });
});

describe("creditPointsPerUsdFromEnv", () => {
  it("defaults to 200 and accepts a positive integer override", () => {
    assert.equal(creditPointsPerUsdFromEnv(undefined), 200);
    assert.equal(creditPointsPerUsdFromEnv(""), 200);
    assert.equal(creditPointsPerUsdFromEnv("abc"), 200);
    assert.equal(creditPointsPerUsdFromEnv("0"), 200);
    assert.equal(creditPointsPerUsdFromEnv("100"), 100);
  });
});
