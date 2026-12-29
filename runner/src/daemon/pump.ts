/**
 * Push delivery: a source whose health answers `push: true` is read by a pump of its own, which keeps one `items` open
 * (`wait`: PUSH_WAIT_S) from the core's cursor and hands each page to the loop. Only the loop passes it (`pass`,
 * discover.ts `sourcePass`), between its ticks, beside a run's step and at its discovery: a pushed signal is handled in
 * the loop's turn, never beside its requests, polls or starts. The pump reads again once its page is passed (the cursor
 * moved). The loop's discovery skips a pumped source. A pump idles while agentd is paused or waits for its repo host,
 * waits out its source's back-off (d.backoff) and, after a read that failed, the loop's interval. It never marks the
 * watchdog: the loop's own marks are the progress it watches. It stops with the daemon or when its source no longer
 * pushes. A polled source keeps the loop's schedule.
 */
import type { ItemsPage, TriggerSource } from "../contracts.js";
import { errorMessage, sleep } from "../util.js";
import { waitingFor } from "./bound.js";
import type { Deps } from "./deps.js";
import { orderedRepos, readItems, sourcePass } from "./discover.js";
import { eventsOf } from "./items.js";

/** The longest `items` waits (trigger@1's own bound). */
const PUSH_WAIT_S = 25;

interface Pump {
  stopping: boolean;
  done: Promise<void>;
}

/** A page a pump read, waiting for the loop's turn; `done` lets the pump read again. */
interface Handed {
  source: TriggerSource;
  page: ItemsPage;
  done: () => void;
}

function wake(): { promise: Promise<"pushed">; fire: () => void } {
  let fire = (): void => {};
  const promise = new Promise<"pushed">((resolve) => {
    fire = () => resolve("pushed");
  });
  return { promise, fire };
}

export class Pumps {
  private readonly running = new Map<string, Pump>();
  private readonly handed: Handed[] = [];
  private woken = wake();
  private readonly d: Deps;

  constructor(d: Deps) {
    this.d = d;
  }

  /** A pump for each bound source that pushes; one whose source no longer does, or is gone, stops. */
  sync(): void {
    const { d } = this;
    const bound = new Set(d.bound().sources);
    const pushes = (name: string): boolean => bound.has(name) && d.health.sources[name]?.push === true;
    for (const [name, pump] of this.running) if (!pushes(name)) pump.stopping = true;
    for (const name of bound) {
      if (!pushes(name) || this.running.has(name)) continue;
      const pump: Pump = { stopping: false, done: Promise.resolve() };
      d.discovery.pumped.add(name);
      this.running.set(name, pump);
      pump.done = this.pump(name, pump).finally(() => {
        this.running.delete(name);
        d.discovery.pumped.delete(name);
      });
    }
  }

  /** Settles when a pump has handed a page over (at once when one waits): what the loop races its waits with. */
  arrived(): Promise<"pushed"> {
    return this.handed.length > 0 ? Promise.resolve("pushed") : this.woken.promise;
  }

  /**
   * The loop's turn: each page handed over goes through the source pass, in the order read. Paused or waiting for the
   * repo host, a page is not passed: nothing is settled, the cursor holds, and its signals come again.
   */
  async pass(): Promise<void> {
    const { d } = this;
    for (let next = this.handed.shift(); next !== undefined; next = this.handed.shift()) {
      try {
        if (d.isPaused() || waitingFor(d) !== null) continue;
        d.watchdog.mark(`passing the signals source ${next.source.name} pushed`);
        await sourcePass(d, next.source, next.page);
      } finally {
        next.done();
      }
    }
  }

  /** Every pump told to stop, the pages not passed let go (their signals come again); a read still open is left. */
  stop(): void {
    for (const pump of this.running.values()) pump.stopping = true;
    for (let next = this.handed.shift(); next !== undefined; next = this.handed.shift()) next.done();
  }

  private hand(source: TriggerSource, page: ItemsPage): Promise<void> {
    return new Promise<void>((done) => {
      this.handed.push({ source, page, done });
      const fired = this.woken;
      this.woken = wake();
      fired.fire();
    });
  }

  private async pump(name: string, pump: Pump): Promise<void> {
    const { d } = this;
    d.log({ level: "info", msg: "reading a source that pushes: its signals as they come", source: name });
    while (!pump.stopping) {
      if (d.isPaused() || waitingFor(d) !== null || d.backoff.rateLimitActive() || d.backoff.rateLimitActive(name)) {
        if (d.backoff.rateLimitActive(name)) d.backoff.sourceDeferred(name);
        await sleep(d.tuning.tickMs);
        continue;
      }
      let read: { source: TriggerSource; page: ItemsPage | null } | null = null;
      try {
        const source = eventsOf(d, name);
        read = { source, page: await readItems(d, orderedRepos(d), source, PUSH_WAIT_S) };
      } catch (error) {
        d.log({ level: "error", msg: "a source's pump failed; it reads again after the loop's interval", source: name, error: errorMessage(error) });
      }
      if (pump.stopping) break;
      if (read === null || read.page === null) {
        await sleep(d.tuning.tickMs * d.tuning.discoveryEveryTicks);
        continue;
      }
      await this.hand(read.source, read.page);
    }
  }
}
