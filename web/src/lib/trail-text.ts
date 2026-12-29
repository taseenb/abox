import type { TrailRecord } from "@api/types";

import { formatCount, formatUsd } from "./format";
import { roleName } from "./roles";


export function stageValueText(value: unknown): string {
  if (typeof value === "string") return value;
  if (value === null || value === undefined) return "null";
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

export const textField = (record: TrailRecord, key: string): string | null => {
  const value = record[key];
  return typeof value === "string" ? value : null;
};
export const numberField = (record: TrailRecord, key: string): number | null => {
  const value = record[key];
  return typeof value === "number" && Number.isFinite(value) ? value : null;
};

/** An agent's account can write the file, so `agent` may be anything. */
export const agentName = (record: TrailRecord): string => {
  const agent = textField(record, "agent");
  return agent !== null && agent !== "" ? roleName(agent) : "session";
};

export const TRAIL_KINDS: ReadonlyArray<readonly [string, string]> = [
  ["assistant", "Steps (model responses)"],
  ["tool", "Tool calls"],
  ["user", "Prompts"],
  ["synthetic", "Injected context"],
  ["shell", "Shell commands"],
  ["idle", "Idle"],
  ["session", "Agent's session starts"],
];

/** Same length in UTF-16 units, so an index of the result is one of `text`: a character whose `toLowerCase` changes
 * the length ("İ") stays as it is. */
export function foldCase(text: string): string {
  const lower = text.toLowerCase();
  if (lower.length === text.length) return lower;
  let out = "";
  for (const char of text) {
    const folded = char.toLowerCase();
    out += folded.length === char.length ? folded : char;
  }
  return out;
}

interface Part {
  text: string;
  match: boolean;
}

export function highlightParts(text: string, query: string): Part[] {
  const words = [...new Set(query.toLowerCase().split(/\s+/).filter((word) => word !== ""))].sort((a, b) => b.length - a.length);
  if (words.length === 0 || text === "") return [{ text, match: false }];
  const lower = foldCase(text);
  const parts: Part[] = [];
  let at = 0;
  let plain = 0;
  while (at < text.length) {
    const word = words.find((candidate) => lower.startsWith(candidate, at));
    if (word === undefined) {
      at += 1;
      continue;
    }
    if (at > plain) parts.push({ text: text.slice(plain, at), match: false });
    parts.push({ text: text.slice(at, at + word.length), match: true });
    at += word.length;
    plain = at;
  }
  if (plain < text.length) parts.push({ text: text.slice(plain), match: false });
  return parts;
}

/** A ledger field's key in words: `cost_usd` is "cost", `re_triage` "re triage". */
export const fieldLabel = (key: string): string => key.replace(/_usd$/, "").replaceAll("_", " ");

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

/** A ledger field's value as the page writes it elsewhere: a list stays a list, tokens and costs as the stat cards say
 * them, a 0..1 confidence in per cent, yes or no, a flat object as its keys in words; anything else as stored. */
export function fieldValue(key: string, value: unknown): string | string[] {
  if (typeof value === "boolean") return value ? "yes" : "no";
  if (typeof value === "number" && key.endsWith("_usd")) return formatUsd(value);
  if (typeof value === "number" && key === "confidence" && value >= 0 && value <= 1) return `${Math.round(value * 100)}%`;
  if (Array.isArray(value) && value.length > 0 && value.every((item) => typeof item === "string")) return value as string[];
  if (isRecord(value)) {
    const { input, output } = value;
    if (typeof input === "number" && typeof output === "number" && Object.keys(value).length === 2) return `${formatCount(input)} in · ${formatCount(output)} out`;
    const entries = Object.entries(value);
    if (entries.length > 0 && entries.every(([, v]) => v === null || ["string", "number", "boolean"].includes(typeof v))) {
      return entries.map(([k, v]) => `${fieldLabel(k)} ${typeof v === "boolean" ? (v ? "yes" : "no") : String(v)}`).join(" · ");
    }
  }
  return stageValueText(value);
}
