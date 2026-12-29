/**
 * agentd's own watchdog: the loop marks its progress (each tick's start, each round of a step's
 * wait, each run polled, each source read); with none for `Tuning.stallMs` it logs the phase it stalled in and exits 70,
 * and the unit's `Restart=on-failure` starts it again (its start recovers a step cut short). The hang it closes is a
 * promise that never settles; a busy event loop starves its timer too, and is not caught.
 */
import { boundText } from "../harness/neutral.js";

/** The code agentd exits with when it stalled (EX_SOFTWARE). */
const STALLED_EXIT = 70;

export class Watchdog {
  private phase = "start";
  private timer: NodeJS.Timeout | null = null;
  /** Fired or stopped: never armed again. */
  private done = false;

  private readonly stallMs: number;
  private readonly log: (event: Record<string, unknown>) => void;
  /** Null: the watchdog is never armed (the in-process tests that do not test it). */
  private readonly exit: ((code: number) => void) | null;

  constructor(stallMs: number, log: (event: Record<string, unknown>) => void, exit: ((code: number) => void) | null) {
    this.stallMs = stallMs;
    this.log = log;
    this.exit = exit;
  }

  /** Progress: the wait starts again, in `phase`. */
  mark(phase: string): void {
    this.phase = phase;
    if (this.exit === null || this.done) return;
    if (this.timer === null) {
      // not unref'd: a hang that holds no handle would otherwise end agentd with 0, which the unit does not restart
      this.timer = setTimeout(() => this.stalled(), this.stallMs);
    } else this.timer.refresh();
  }

  /** Where the loop is now, no progress: what the error line names if it stalls there. */
  at(phase: string): void {
    this.phase = phase;
  }

  /** For good: the loop ended (or runs one tick). */
  stop(): void {
    this.done = true;
    if (this.timer !== null) clearTimeout(this.timer);
    this.timer = null;
  }

  private stalled(): void {
    this.done = true;
    this.timer = null;
    this.log({
      level: "error",
      msg: `agentd made no progress for ${boundText(this.stallMs)}; exiting for the service to restart it`,
      phase: this.phase,
    });
    this.exit?.(STALLED_EXIT);
  }
}
