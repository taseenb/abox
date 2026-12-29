// The core's model references and run texts, the extension's own copy (it imports nothing of runner/src;
// runner/test/harness-client-opencode.test.ts holds the two equal).

export const ROLES = ["triage", "lead", "builder", "reviewer", "explorer"] as const;
type Role = (typeof ROLES)[number];

export interface ModelRef {
  providerID: string;
  id: string;
  variant?: string;
}

export type RoleModels = Record<Role, ModelRef>;

const refRule = (value: string): string =>
  value.includes("#") ? "must be provider/model or provider/model#variant" : "must be provider/model";

/**
 * Only the first slash separates the provider; a variant follows one `#`. Fail closed: a malformed value must not
 * resolve to a server default (a missing credential falls back to a free model).
 */
export function parseModelRef(model: string): ModelRef {
  const value = model.trim();
  const match = /^([^/#\s]+)\/([^/#\s][^#\s]*)(?:#([A-Za-z0-9._-]+))?$/.exec(value);
  if (!match || !match[1] || !match[2]) {
    throw new Error(`extensions.opencode.models.default ${refRule(value)}, got "${model}"`);
  }
  return match[3] ? { providerID: match[1], id: match[2], variant: match[3] } : { providerID: match[1], id: match[2] };
}

export const modelString = (ref: ModelRef): string =>
  ref.variant === undefined ? `${ref.providerID}/${ref.id}` : `${ref.providerID}/${ref.id}#${ref.variant}`;

/** Every call to the OpenCode server is short (a prompt only queues its message): one bound for all. */
export const HARNESS_CALL_MS = 60_000;

/** "60 s", "50 ms": a bound as an error line says it. */
export function boundText(ms: number): string {
  return ms >= 1000 && ms % 1000 === 0 ? `${ms / 1000} s` : `${ms} ms`;
}

/** What a run's session is told when the server restarted under its turn (`prompt {wake: true}`) and gave no text. */
export const WAKE_TEXT =
  "The server restarted while you were working. Continue from where you left off without repeating completed work.";

/** The rejection a pending permission gets: a reject with no message permanently wedges an OpenCode session. */
export const HEADLESS_REJECTION = "abox runs headless";
