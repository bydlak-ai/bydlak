import { readFile } from "fs/promises";

export interface Config {
  name: string;
  retries: number;
}

export type Handler = (input: string) => Promise<string>;

export enum Level {
  Debug,
  Info,
}

export class Service {
  constructor(private readonly config: Config) {}

  async load(path: string): Promise<string> {
    const text = await readFile(path, "utf8");
    return text.trim();
  }
}

export function createService(config: Config): Service {
  return new Service(config);
}
