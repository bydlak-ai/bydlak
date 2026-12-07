import { setTimeout as sleep } from 'node:timers/promises';

export async function waitWhenIdle(config, log) {
  const delay = config.idlePollSeconds / 1000;
  log.info({ delayMs: delay }, 'idle sleep');
  await sleep(delay);
}
