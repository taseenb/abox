// HostError: the failure a trigger source's, a repo host's or a harness's operation answers with, shared by the contracts
// (trigger@1, repo-host@1 and agent-harness@1 re-export it). The box's Node runs this file with type stripping: no enum,
// no namespace, no parameter property, `import type` for a type.

/**
 * Why a trigger source's or a repo host's operation failed, as its implementation classifies it: `auth` (its
 * credential was refused), `rate` (rate limited; `retry_after` seconds when it knows), `transient` (ask again),
 * `refused` (this request will not work again). Over HTTP: 401, 429, 503, and 403/404/409/422.
 */
export type HostErrorKind = "auth" | "rate" | "transient" | "refused";

/** A non-2xx answer's body; `kind` is absent in the caller's own refusal (a 403); the core shows `hint` as it is. */
export interface HostErrorBody {
  error: string;
  kind?: HostErrorKind;
  retry_after?: number;
  hint?: string;
}

// one brand for every copy of this file (each extension carries its kit, extensions/ID/contracts/, so a
// test or a host that loads two copies in one process still knows the other's HostError): instanceof reads it
const HOST_ERROR: unique symbol = Symbol.for("abox.contracts.HostError");

export class HostError extends Error {
  readonly kind: HostErrorKind;
  readonly retry_after?: number;
  readonly hint?: string;

  constructor(kind: HostErrorKind, message: string, options: { retry_after?: number; hint?: string; cause?: unknown } = {}) {
    super(message, options.cause === undefined ? undefined : { cause: options.cause });
    this.name = "HostError";
    this.kind = kind;
    if (options.retry_after !== undefined) this.retry_after = options.retry_after;
    if (options.hint !== undefined) this.hint = options.hint;
  }

  get [HOST_ERROR](): true {
    return true;
  }

  static override [Symbol.hasInstance](value: unknown): boolean {
    return typeof value === "object" && value !== null && (value as { [HOST_ERROR]?: unknown })[HOST_ERROR] === true;
  }
}

export function isHostError(error: unknown): error is HostError {
  return error instanceof HostError;
}
