import type { Config, RetrySettings } from "./config.d";

const DEFAULT_RETRIES: RetrySettings = { maxAttempts: 3, baseDelayMs: 200, maxDelayMs: 5000 };

export class ConfigError extends Error {}

/**
 * parseConfig reads the JSON config the web client is served, fills in
 * defaults and validates the values. Retry settings fall back to
 * DEFAULT_RETRIES when the server does not send them.
 */
export function parseConfig(raw: string): Config {
  let data: Record<string, unknown>;
  try {
    data = JSON.parse(raw);
  } catch (e) {
    throw new ConfigError(`config is not valid JSON: ${e}`);
  }
  const apiUrl = String(data.apiUrl ?? "");
  if (!apiUrl.startsWith("https://")) {
    throw new ConfigError("apiUrl must be an https URL");
  }
  const retries = { ...DEFAULT_RETRIES, ...(data.retries as Partial<RetrySettings> | undefined) };
  if (retries.maxAttempts < 1) {
    throw new ConfigError("retries.maxAttempts must be at least 1");
  }
  return {
    apiUrl,
    retries,
    locale: typeof data.locale === "string" ? data.locale : "en",
  };
}
