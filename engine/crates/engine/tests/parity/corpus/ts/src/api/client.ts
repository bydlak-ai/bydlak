import { parseConfig } from "../config";
import type { RetrySettings } from "../config.d";

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/** fetchWithRetry retries failed requests and 5xx answers with exponential backoff. */
export async function fetchWithRetry(url: string, init: RequestInit, retries: RetrySettings): Promise<Response> {
  let lastError: unknown;
  for (let attempt = 0; attempt < retries.maxAttempts; attempt++) {
    try {
      const res = await fetch(url, init);
      if (res.status < 500) return res;
      lastError = new Error(`server answered ${res.status}`);
    } catch (e) {
      lastError = e;
    }
    await sleep(Math.min(retries.baseDelayMs * 2 ** attempt, retries.maxDelayMs));
  }
  throw lastError;
}

export class ApiClient {
  private readonly config;

  constructor(rawConfig: string) {
    this.config = parseConfig(rawConfig);
  }

  async getOrder(id: string): Promise<unknown> {
    const res = await fetchWithRetry(`${this.config.apiUrl}/orders/${id}`, { method: "GET" }, this.config.retries);
    return res.json();
  }
}
