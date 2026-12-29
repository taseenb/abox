import type { Message, ToolCall } from "../contracts.js";

/**
 * Pure functions of the lead's transcript. A verdict is a progress signal, never a trust gate. Shapes verified on a
 * real server: runner/test/fixtures/README.md.
 */

type ReviewVerdict = "approve" | "changes_requested" | "unknown";
type Severity = "blocking" | "minor";

export interface Finding {
  id: string;
  severity: Severity;
  file: string;
  line: number | null;
  message: string;
}

interface ParsedReview {
  verdict: ReviewVerdict;
  /** `text`: a free-text `APPROVE` / `NEEDS_CHANGES` first line. */
  source: "json" | "text" | "none";
  summary: string;
  findings: Finding[];
  blockingIds: string[];
}

export interface ReviewState {
  rounds: number;
  lastVerdict: ReviewVerdict | null;
  blockingIds: string[];
  /** Clipped, sorted by id; model text, so public use goes through `publicText`. */
  blocking: Finding[];
  repeated: boolean;
}

export const NO_REVIEW: ReviewState = { rounds: 0, lastVerdict: null, blockingIds: [], blocking: [], repeated: false };

const MAX_FINDINGS = 20;
const MAX_TEXT = 300;
const SUBAGENT_TOOL = "subagent";
const REVIEWER = "reviewer";

const UNKNOWN: ParsedReview = { verdict: "unknown", source: "none", summary: "", findings: [], blockingIds: [] };

function clip(value: unknown): string {
  return typeof value === "string" ? value.trim().slice(0, MAX_TEXT) : "";
}

function firstObject(text: string): string | null {
  const start = text.indexOf("{");
  if (start < 0) return null;
  let depth = 0;
  let inString = false;
  let escaped = false;
  for (let i = start; i < text.length; i += 1) {
    const ch = text[i];
    if (inString) {
      if (escaped) escaped = false;
      else if (ch === "\\") escaped = true;
      else if (ch === '"') inString = false;
      continue;
    }
    if (ch === '"') inString = true;
    else if (ch === "{") depth += 1;
    else if (ch === "}") {
      depth -= 1;
      if (depth === 0) return text.slice(start, i + 1);
    }
  }
  return null;
}

function unwrap(text: string): string {
  return text
    .replace(/^\s*<subagent\b[^>]*>/, "")
    .replace(/<\/subagent>\s*$/, "")
    .trim();
}

/** Exactly `APPROVE` or `NEEDS_CHANGES` on the first line (formatting marks tolerated). */
function textVerdict(text: string): ParsedReview {
  const first = (text.split("\n").find((line) => line.trim() !== "") ?? "").trim();
  if (first.length > 100) return UNKNOWN;
  const word = first.replace(/^[\s*`_#>-]+|[\s*`_.:]+$/g, "");
  if (word === "APPROVE") return { ...UNKNOWN, verdict: "approve", source: "text" };
  if (word === "NEEDS_CHANGES") return { ...UNKNOWN, verdict: "changes_requested", source: "text" };
  return UNKNOWN;
}

/** Anything but the exact contract is `unknown`, never `approve` (nor an `approve` with a blocking finding). */
export function parseReview(reply: string): ParsedReview {
  const text = unwrap(reply);
  // Where the object may be, most likely first. A fence is not tried first: a finding's message can hold a fenced
  // snippet of its own. No `\s*` beside the group: on a long run of spaces it would hold agentd for minutes.
  const wholeFence = /^```(?:json)?([\s\S]*?)```$/i.exec(text);
  const anyFence = /```(?:json)?([\s\S]*?)```/i.exec(text);
  const candidates = [
    text.startsWith("{") ? firstObject(text) : null,
    wholeFence ? firstObject(wholeFence[1] ?? "") : null,
    anyFence ? firstObject(anyFence[1] ?? "") : null,
    firstObject(text),
  ];
  let raw: unknown;
  for (const candidate of candidates) {
    if (!candidate) continue;
    try {
      const parsed: unknown = JSON.parse(candidate);
      if (typeof parsed === "object" && parsed !== null && !Array.isArray(parsed)) {
        raw = parsed;
        break;
      }
    } catch {
    }
  }
  if (raw === undefined) return textVerdict(text);
  const obj = raw as Record<string, unknown>;
  if (obj.verdict !== "approve" && obj.verdict !== "changes_requested") return UNKNOWN;
  const list = obj.findings === undefined ? [] : obj.findings;
  if (!Array.isArray(list) || list.length > MAX_FINDINGS) return UNKNOWN;

  const findings: Finding[] = [];
  for (const item of list) {
    if (typeof item !== "object" || item === null || Array.isArray(item)) return UNKNOWN;
    const f = item as Record<string, unknown>;
    if (f.severity !== "blocking" && f.severity !== "minor") return UNKNOWN;
    const id = clip(f.id);
    if (!id) return UNKNOWN;
    findings.push({
      id,
      severity: f.severity,
      file: clip(f.file),
      line: typeof f.line === "number" && Number.isInteger(f.line) && f.line > 0 ? f.line : null,
      message: clip(f.message),
    });
  }
  const blockingIds = findings.filter((f) => f.severity === "blocking").map((f) => f.id).sort();
  if (obj.verdict === "approve" && blockingIds.length > 0) return UNKNOWN;
  return { verdict: obj.verdict, source: "json", summary: clip(obj.summary), findings, blockingIds };
}

function toolText(part: ToolCall): string {
  return part.output
    .filter((entry) => entry.type === "text" && typeof entry.text === "string")
    .map((entry) => entry.text)
    .join("\n");
}

function calledAgent(part: ToolCall): string | null {
  const input = part.input;
  if (typeof input !== "object" || input === null) return null;
  const value = (input as Record<string, unknown>).agent;
  return typeof value === "string" ? value.trim().toLowerCase() : null;
}

/** The child session a call ran in: its result's, else a follow-up's own `sessionID` input. */
function childOf(part: ToolCall): string | null {
  if (part.child) return part.child;
  const input = part.input;
  if (typeof input !== "object" || input === null) return null;
  const value = (input as Record<string, unknown>).sessionID;
  return typeof value === "string" && value !== "" ? value : null;
}

function isReviewerCall(part: ToolCall): boolean {
  return part.name === SUBAGENT_TOOL && calledAgent(part) === REVIEWER;
}

/**
 * A harness may run a subagent in the background (the fixtures' README names it): the call completes at once with a
 * notice naming its child (`(sessionID: X)`), never the inline reply's `<subagent sessionID="X">` wrapper. The
 * narrowest sure test.
 */
function isNotice(part: ToolCall): boolean {
  const child = childOf(part);
  if (child === null) return false;
  const text = toolText(part).trim();
  return !text.startsWith("<subagent") && text.includes(`(sessionID: ${child})`);
}

interface BackgroundResult {
  session: string;
  state: string;
  body: string;
}

// The header (bounded: many open tags must stay cheap) up to its first `>`; the body up to the closing tag (or the end of a cut text).
const BACKGROUND_RESULT = /<background-result\b([^>]{0,4096})>([\s\S]*?)(?:<\/background-result>|$)/g;

function attribute(header: string, name: string): string | null {
  return new RegExp(`(?:^|\\s)${name}="([^"]*)"`).exec(header)?.[1] ?? null;
}

/** A background subagent's report: a synthetic message of the lead's session, one per finished round of work. */
function backgroundResults(message: Message): BackgroundResult[] {
  if (message.kind !== "synthetic") return [];
  const out: BackgroundResult[] = [];
  for (const match of message.text.matchAll(BACKGROUND_RESULT)) {
    const header = match[1] ?? "";
    const session = attribute(header, "sessionID");
    if (attribute(header, "kind") !== "subagent" || !session) continue;
    out.push({ session, state: attribute(header, "state") ?? "", body: match[2] ?? "" });
  }
  return out;
}

/**
 * A call to a subagent's session that may be the reviewer's: it names the reviewer, or no agent (a follow-up that names
 * only the session). A call that names another agent is that agent's, whatever session it gives.
 */
function sessionCall(part: ToolCall): string | null {
  if (part.name !== SUBAGENT_TOOL) return null;
  const agent = calledAgent(part);
  return !agent || agent === REVIEWER ? childOf(part) : null;
}

/**
 * The reviewer's child sessions, and the calls to them run in the background, each by its own
 * evidence: its output is the notice, or a report of its session comes before that session's next call. An inline call
 * stays inline whatever its session does later, so its round is kept once a follow-up runs in the background.
 */
function reviewerCalls(messages: readonly Message[]): { children: Set<string>; background: Set<ToolCall> } {
  const children = new Set<string>();
  for (const message of messages) {
    if (message.kind !== "assistant") continue;
    for (const part of message.tools) {
      const child = isReviewerCall(part) ? childOf(part) : null;
      if (child !== null) children.add(child);
    }
  }
  const background = new Set<ToolCall>();
  const last = new Map<string, ToolCall>();
  for (const message of messages) {
    for (const result of backgroundResults(message)) {
      const call = last.get(result.session);
      if (call !== undefined) background.add(call);
    }
    if (message.kind !== "assistant") continue;
    for (const part of message.tools) {
      const child = sessionCall(part);
      if (child === null || !children.has(child)) continue;
      last.set(child, part);
      if (isNotice(part)) background.add(part);
    }
  }
  return { children, background };
}

/**
 * An unparseable reply is a round with verdict `unknown`. A round is an inline call's reply (its own output) or a
 * report of a reviewer's child (a follow-up to the same session reports again): a background call is not a round, a
 * report whose state is not `completed` is one with verdict `unknown`, another agent's report is none. A follow-up
 * that names a reviewer's session is the reviewer's call.
 */
export function reviewState(messages: readonly Message[]): ReviewState {
  const calls = reviewerCalls(messages);
  const rounds: ParsedReview[] = [];
  for (const message of messages) {
    for (const result of backgroundResults(message)) {
      if (!calls.children.has(result.session)) continue;
      rounds.push(result.state === "completed" ? parseReview(result.body) : UNKNOWN);
    }
    if (message.kind !== "assistant") continue;
    for (const part of message.tools) {
      const child = sessionCall(part);
      if (!isReviewerCall(part) && (child === null || !calls.children.has(child))) continue;
      if (part.status !== "completed" && part.status !== "error") continue;
      if (calls.background.has(part)) continue;
      rounds.push(part.status === "completed" ? parseReview(toolText(part)) : UNKNOWN);
    }
  }
  const last = rounds.at(-1);
  if (!last) return { ...NO_REVIEW };
  const before = rounds.at(-2);
  const repeated =
    before !== undefined &&
    last.verdict === "changes_requested" &&
    before.verdict === "changes_requested" &&
    last.blockingIds.length > 0 &&
    last.blockingIds.join("\n") === before.blockingIds.join("\n");
  const blocking = last.findings.filter((f) => f.severity === "blocking").sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  return { rounds: rounds.length, lastVerdict: last.verdict, blockingIds: last.blockingIds, blocking, repeated };
}

/**
 * A child session can settle before the lead's call completes: a read in that gap sees one round fewer. A background
 * reviewer's session is in flight while its last background call has no report after it.
 */
export function reviewCallsInFlight(messages: readonly Message[]): number {
  const calls = reviewerCalls(messages);
  const lastCall = new Map<string, number>();
  const lastReport = new Map<string, number>();
  let open = 0;
  messages.forEach((message, index) => {
    for (const result of backgroundResults(message)) lastReport.set(result.session, index);
    if (message.kind !== "assistant") return;
    for (const part of message.tools) {
      const child = sessionCall(part);
      if (!isReviewerCall(part) && (child === null || !calls.children.has(child))) continue;
      if (part.status !== "completed" && part.status !== "error") open += 1;
      else if (child !== null && calls.background.has(part)) lastCall.set(child, index);
      else if (child !== null) lastCall.delete(child);
    }
  });
  for (const [child, index] of lastCall) if ((lastReport.get(child) ?? -1) < index) open += 1;
  return open;
}

/** `limit` rounds still asking for changes, or the same blocking findings twice; non-positive disables it. */
export function limitReached(review: ReviewState, limit: number): boolean {
  if (!Number.isInteger(limit) || limit <= 0) return false;
  if (review.lastVerdict !== "changes_requested") return false;
  return review.rounds >= limit || review.repeated;
}
