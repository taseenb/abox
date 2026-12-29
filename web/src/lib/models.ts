import type { CatalogModel, CatalogProvider, OpModel, OpModelSet } from "@api/types";

import { keyed, priceShort, priceText } from "./catalog";
import { ROLES, type Role } from "./settings";

/** The Models page's rows: the three the box has (default, small, the abox agent's), then the roles, in the order
 * `abox model` lists them. */

export const SLOTS = ["default", "small", "abox", ...ROLES] as const;
export type Slot = (typeof SLOTS)[number];

const isRole = (slot: Slot): slot is Role => slot !== "default" && slot !== "small" && slot !== "abox";

/** model.show's `kind` for the row. */
export const kindOf = (slot: Slot): string => (isRole(slot) ? `role ${slot}` : slot);

/** model.set's target (a role's name with it). */
export const targetOf = (slot: Slot): { target: "default" | "small" | "abox" | "role"; role?: Role } => (isRole(slot) ? { target: "role", role: slot } : { target: slot });

/** How a sentence names the row. */
export const labelOf = (slot: Slot): string =>
  slot === "default" ? "the default model" : slot === "small" ? "the small model" : slot === "abox" ? "the abox agent" : `the ${slot} role`;

export const ROLE_NOTES: Record<Slot, string> = {
  default: "Every agent's model unless its role has its own.",
  small: "Writes session titles. It is also the model of an extension that has no model of its own, if the extension can use the small model's provider.",
  abox: "Answers abox ask: questions about abox and this box, without tools. If this role has no model, the default model answers.",
  triage: "Reads the thread and gives its verdict (read-only).",
  lead: "Leads a run. It gives the edits to the builders and the review to the reviewer.",
  builder: "Makes one requested change in the working tree and runs the tests.",
  reviewer: "Reviews the uncommitted diff and the test results (read-only).",
  explorer: "Answers questions about the repository on a thread (read-only).",
};

/** A change waiting for Review and save: a model with its variant, or `ref` null for none (the small model, the abox
 * agent's and the roles only: the abox agent and a role then use the default model). The catalog's model and provider as they were when it was chosen. */
export interface Staged {
  ref: string | null;
  model?: CatalogModel;
  provider?: CatalogProvider | undefined;
}

export type Changes = Partial<Record<Slot, Staged>>;

/** One change in the page's order, with the model it replaces. */
export interface Change {
  slot: Slot;
  was: OpModel | undefined;
  now: Staged;
}

export const changeList = (changes: Changes, saved: (slot: Slot) => OpModel | undefined): Change[] =>
  SLOTS.flatMap((slot) => {
    const now = changes[slot];
    return now === undefined ? [] : [{ slot, was: saved(slot), now }];
  });

/** Stages `now` for the row, or drops the row's change when `now` is what the box already has. */
export function stage(changes: Changes, slot: Slot, now: Staged | null, saved: OpModel | undefined): Changes {
  const next = { ...changes };
  if (now === null || now.ref === (saved?.ref ?? null)) delete next[slot];
  else next[slot] = now;
  return next;
}

export type KeyState = "sealed" | "sign-in" | "no key";

const savedKey = (model: OpModel): KeyState => (model.key_sealed ? "sealed" : model.sign_in === true ? "sign-in" : "no key");
export const providerKey = (provider: CatalogProvider | undefined): KeyState =>
  provider?.key_sealed === true ? "sealed" : provider?.sign_in === true ? "sign-in" : "no key";

/** What a row of the roles table shows: the staged change over the saved model; `ref` null when the row has none. */
export interface SlotView {
  slot: Slot;
  staged: boolean;
  ref: string | null;
  /** `0.15/0.6` (dollars per million tokens in and out); else the box's word: no price, not found, not checked. */
  price: string;
  priced: boolean;
  priceTitle: string;
  key: KeyState | null;
  notes: string[];
}

export function slotView(slot: Slot, saved: OpModel | undefined, staged: Staged | undefined): SlotView {
  if (staged !== undefined) {
    if (staged.ref === null || staged.model === undefined) return { slot, staged: true, ref: null, price: "", priced: false, priceTitle: "", key: null, notes: [] };
    const cost = staged.model.cost;
    return { slot, staged: true, ref: staged.ref, price: priceShort(cost), priced: cost !== null, priceTitle: priceText(cost), key: providerKey(staged.provider), notes: [] };
  }
  if (saved === undefined) return { slot, staged: false, ref: null, price: "", priced: false, priceTitle: "", key: null, notes: [] };
  const priced = typeof saved.input === "number" && typeof saved.output === "number";
  return {
    slot,
    staged: false,
    ref: saved.ref,
    price: priced ? `${saved.input}/${saved.output}` : saved.price,
    priced,
    priceTitle: saved.price,
    key: savedKey(saved),
    notes: saved.notes ?? [],
  };
}

/** The provider whose key the change needs before model.set: one the box has no key for and no sign-in runs (a provider
 * needing more than one key is never staged). */
export const keyNeeded = (now: Staged): string | null => (now.ref !== null && now.model !== undefined && !keyed(now.provider) ? now.model.provider : null);

/** model.set's arguments for the change, without its step; harness: the one whose models change (none: the harness of runs that name none). */
export const setArgs = (change: Change, harness?: string): object => ({
  ...(harness !== undefined ? { harness } : {}),
  ...targetOf(change.slot),
  ...(change.now.ref === null ? { clear: true } : { ref: change.now.ref }),
});

const capital = (text: string) => `${text.charAt(0).toUpperCase()}${text.slice(1)}`;

export interface Said {
  variant: "info" | "warning";
  text: string;
}

/** A saved change in a sentence, as the CLI says it. */
export function savedText(change: Change, result: OpModelSet): Said {
  const label = capital(labelOf(change.slot));
  if (change.now.ref === null) {
    return { variant: "info", text: change.slot === "small" ? "The small model is cleared." : `${label} uses the default model again.` };
  }
  if (!result.applied) return { variant: "warning", text: `${label} is now ${result.ref}, but the box's configuration was not applied. Run sudo abox config sync on the box.` };
  if (!result.key_sealed && change.now.provider?.sign_in !== true) {
    return { variant: "warning", text: `${label} is now ${result.ref}, but its provider has no key yet. Add the key under Providers.` };
  }
  return { variant: "info", text: `${label} is now ${result.ref}.` };
}
