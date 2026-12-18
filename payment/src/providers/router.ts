import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { PaymentProvider, PaymentProviderName } from "./types.js";

export const PAYMENT_PROVIDER_NAMES: readonly PaymentProviderName[] = ["creem", "waffo"];
export const PAYMENT_ROUTER_STRATEGIES = ["single"] as const;
export type PaymentRouterStrategy = (typeof PAYMENT_ROUTER_STRATEGIES)[number];

export type PaymentRouterSource = "configmap" | "env" | "default";

export type PaymentRouterConfig = {
  provider: PaymentProviderName;
  strategy: PaymentRouterStrategy;
  source: PaymentRouterSource;
};

export type PaymentRouterInspection = {
  provider: string;
  strategy: string;
  source: string | "invalid";
  available: boolean;
  error?: string;
};

/** The configured provider value is malformed or uses an unknown provider. */
export class PaymentRouterConfigError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "PaymentRouterConfigError";
  }
}

/** The active provider has no usable credentials in this BFF process. */
export class PaymentProviderUnavailableError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "PaymentProviderUnavailableError";
  }
}

export type PaymentRouterOptions = {
  providers: Partial<Record<PaymentProviderName, PaymentProvider>>;
  /**
   * Directory of the ConfigMap volume mount. It must contain a `provider` file
   * (and optionally a `strategy` file). Missing files fall through to env /
   * default; unreadable or invalid values fail loudly.
   */
  configDir?: string;
  envProvider?: string;
  /** Safe default for deployments that do not mount the ConfigMap yet. */
  defaultProvider?: PaymentProviderName;
};

function parseProvider(value: string, origin: string): PaymentProviderName {
  const normalized = value.trim().toLowerCase();
  if (normalized === "creem" || normalized === "waffo") {
    return normalized;
  }
  throw new PaymentRouterConfigError(
    `Unsupported payment provider ${JSON.stringify(value)} from ${origin}; expected "creem" or "waffo"`,
  );
}

function parseStrategy(value: string, origin: string): PaymentRouterStrategy {
  const normalized = value.trim().toLowerCase();
  if (normalized === "" || normalized === "single") {
    return "single";
  }
  throw new PaymentRouterConfigError(
    `Unsupported payment router strategy ${JSON.stringify(value)} from ${origin}; only "single" is implemented`,
  );
}

function readOptionalFile(path: string, label: string): string | undefined {
  try {
    return readFileSync(path, "utf8").trim();
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") {
      return undefined;
    }
    throw new PaymentRouterConfigError(`Could not read payment router ${label} from ${path}: ${(error as Error).message}`);
  }
}

/**
 * Static PaymentRouter: selects exactly one MoR from config. No country,
 * amount or A/B strategy is implemented; `strategy: single` is the seam future
 * routing strategies can plug into.
 *
 * The ConfigMap-backed files are read on every resolve() call so changing the
 * active provider does not require a BFF restart (Kubernetes updates projected
 * volumes in the background; the next request after the file changes uses it).
 */
export class PaymentRouter {
  readonly providers: Partial<Record<PaymentProviderName, PaymentProvider>>;
  private readonly configDir?: string;
  private readonly envProvider?: string;
  private readonly defaultProvider: PaymentProviderName;

  constructor(options: PaymentRouterOptions) {
    this.providers = options.providers;
    this.configDir = options.configDir?.trim() || undefined;
    this.envProvider = options.envProvider;
    this.defaultProvider = options.defaultProvider ?? "waffo";
  }

  /** Reads provider/strategy fresh from the ConfigMap files, then env, then default. */
  readConfig(): PaymentRouterConfig {
    let providerRaw: string | undefined;
    let strategyRaw: string | undefined;
    let source: PaymentRouterSource = "default";

    if (this.configDir) {
      providerRaw = readOptionalFile(join(this.configDir, "provider"), "provider");
      strategyRaw = readOptionalFile(join(this.configDir, "strategy"), "strategy");
      if (providerRaw !== undefined) {
        source = "configmap";
      }
    }

    if (providerRaw === undefined || providerRaw === "") {
      const envValue = this.envProvider?.trim();
      if (envValue) {
        providerRaw = envValue;
        source = "env";
      }
    }

    if (providerRaw === undefined || providerRaw === "") {
      providerRaw = this.defaultProvider;
      source = "default";
    }

    const provider = parseProvider(providerRaw, source);
    const strategy = parseStrategy(strategyRaw ?? "", strategyRaw === undefined ? "default" : "configmap");
    return { provider, strategy, source };
  }

  /** Resolves the provider to use for the next checkout; throws on invalid config. */
  resolve(): { provider: PaymentProvider; providerName: PaymentProviderName; strategy: PaymentRouterStrategy; source: PaymentRouterSource } {
    const config = this.readConfig();
    const provider = this.providers[config.provider];
    if (!provider) {
      throw new PaymentProviderUnavailableError(
        `Payment provider "${config.provider}" is selected by ${config.source} but is not configured in this BFF (missing credentials)`,
      );
    }
    return {
      provider,
      providerName: config.provider,
      strategy: config.strategy,
      source: config.source,
    };
  }

  /** Non-throwing view for /healthz; no credentials are exposed. */
  inspect(): PaymentRouterInspection {
    try {
      const config = this.readConfig();
      return {
        provider: config.provider,
        strategy: config.strategy,
        source: config.source,
        available: Boolean(this.providers[config.provider]),
      };
    } catch (error) {
      return {
        provider: "",
        strategy: "",
        source: "invalid",
        available: false,
        error: (error as Error).message,
      };
    }
  }
}
