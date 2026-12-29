import type { OpExtension, OpExtStatus } from "@api/types";

import type { Tone } from "@/lib/tones";

export type Status = OpExtStatus["extensions"][number];

export type Change =
  | { kind: "stage" }
  | { kind: "options"; ext: OpExtension }
  | { kind: "add"; ext: OpExtension; options: Record<string, unknown> }
  | { kind: "update"; ext: OpExtension; back?: string }
  | { kind: "remove"; ext: OpExtension }
  | { kind: "purge"; ext: OpExtension }
  | { kind: "backup"; ext: OpExtension }
  | { kind: "restore"; ext: OpExtension }
  | { kind: "ops"; ext: OpExtension };

export const nameOf = (ext: OpExtension): string => (ext.name !== "" ? ext.name : ext.id);

/** An outside extension the admin's file and the box do not have: only its tree is left, in the outside catalog. */
export const keptTree = (ext: OpExtension): boolean => ext.origin === "outside" && ext.configured !== true && (ext.installed ?? "") === "";

/**
 * An extension's state in the CLI's words (`extflow.Entry.State`): broken (its tree does not load), failed (its last
 * apply), removing (installed, no longer in the configuration), installed, added (in the configuration, not installed
 * yet) or available.
 */
export type ExtState = "broken" | "failed" | "removing" | "installed" | "added" | "available";

export function extState(ext: OpExtension): ExtState {
  const inConfig = ext.configured !== false;
  const installed = (ext.installed ?? "") !== "";
  if (ext.status === "broken") return "broken";
  if (ext.status === "failed") return "failed";
  if (installed && !inConfig) return "removing";
  if (installed) return "installed";
  if (ext.configured === true) return "added";
  return "available";
}

export const STATE_TONE: Record<ExtState, Tone> = { installed: "ok", added: "warn", removing: "warn", broken: "error", failed: "error", available: "neutral" };
