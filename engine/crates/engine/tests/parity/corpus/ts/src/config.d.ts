export interface RetrySettings {
  maxAttempts: number;
  baseDelayMs: number;
  maxDelayMs: number;
}

export interface Config {
  apiUrl: string;
  retries: RetrySettings;
  locale: string;
}
