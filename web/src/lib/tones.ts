import { Activity, Circle, CircleCheck, CirclePause, CircleX, Info, TriangleAlert, type LucideIcon } from "lucide-react";

/**
 * The one status system: every badge, dot and status column says its state with a tone, an icon and a
 * word, never with colour alone. Run outcomes, units, doctor's checks, probes and the audit trail map onto it.
 * `running` and `info` are drawn in the ink (`--info`), as the links: colour is for a state that asks for attention, and
 * for the agents.
 */
export type Tone = "ok" | "warn" | "error" | "info" | "neutral" | "running" | "paused";

export interface ToneLook {
  icon: LucideIcon;
  /** the text colour */
  text: string;
  /** a badge: border, ground and text */
  badge: string;
  /** a dot's fill */
  dot: string;
}

export const TONES: Record<Tone, ToneLook> = {
  ok: { icon: CircleCheck, text: "text-success", badge: "border-success/30 bg-success/10 text-success", dot: "bg-success" },
  warn: { icon: TriangleAlert, text: "text-warning", badge: "border-warning/30 bg-warning/10 text-warning", dot: "bg-warning" },
  error: { icon: CircleX, text: "text-destructive", badge: "border-destructive/30 bg-destructive/10 text-destructive", dot: "bg-destructive" },
  info: { icon: Info, text: "text-info", badge: "border-info/30 bg-info/10 text-info", dot: "bg-info" },
  neutral: { icon: Circle, text: "text-muted-foreground", badge: "border-line bg-raised text-muted-foreground", dot: "bg-muted-foreground" },
  running: { icon: Activity, text: "text-info", badge: "border-info/30 bg-info/10 text-info", dot: "bg-info" },
  paused: { icon: CirclePause, text: "text-warning", badge: "border-warning/30 bg-warning/10 text-warning", dot: "bg-warning" },
};

export const TONE_NAMES = Object.keys(TONES) as Tone[];

const pick = (table: Record<string, Tone>, key: string, fallback: Tone): Tone => (Object.hasOwn(table, key) ? (table[key] as Tone) : fallback);

/** A run's outcome (the ledger's word). */
export const outcomeTone = (outcome: string): Tone =>
  pick(
    {
      delivered: "ok",
      corrected: "ok",
      "change-merged": "ok",
      answered: "info",
      running: "running",
      "needs-info": "warn",
      "needs-info-exhausted": "warn",
      blocked: "error",
      cancelled: "warn",
    },
    outcome,
    "neutral",
  );

/** A systemd unit's active state; any other (inactive, deactivating) is a warning: Health lists the always-on services only. */
export const unitTone = (state: string): Tone => pick({ active: "ok", failed: "error", activating: "running", reloading: "running" }, state, "warn");

/** A doctor check's status. */
export const checkTone = (status: string): Tone => pick({ ok: "ok", warn: "warn", fail: "error", plan: "info" }, status, "neutral");

/** An audited operation's outcome. */
export const auditTone = (outcome: string): Tone => pick({ ok: "ok", refused: "warn", failed: "error" }, outcome, "neutral");
