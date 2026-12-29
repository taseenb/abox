/** A token (classic or fine-grained): its token source (the one token for every repository and use) and its expiry header's time. */
import type { TokenSource, TokenUse } from "../api/types.ts";
import { HINTS } from "./hints.ts";

/** A rejected token's hint (the hint table's). */
export const TOKEN_REJECTED_HINT = HINTS.tokenRejected;

/** The token source of a PAT. */
export class PatTokens implements TokenSource {
  readonly rejectedHint = TOKEN_REJECTED_HINT;
  private readonly value: string;

  constructor(value: string) {
    this.value = value;
  }

  async token(_repo: string | null, _use: TokenUse): Promise<string> {
    return this.value;
  }
}

const pad2 = String.raw`(\d{2})`;
const ZONED = new RegExp(String.raw`^(\d{4})-${pad2}-${pad2} ${pad2}:${pad2}:${pad2}(?: ([+-])(\d{2})(\d{2}))?(?: ([A-Z]{3,5}))?$`);
const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/;

/** The expiry header's time (several layouts, RFC 3339; a zone by abbreviation alone is UTC); null when it does not read. */
export function parseExpiry(text: string): number | null {
  const m = ZONED.exec(text);
  if (m && (m[7] !== undefined || m[10] !== undefined)) {
    const [year, month, day, hour, minute, second] = m.slice(1, 7).map(Number) as [number, number, number, number, number, number];
    if (month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || second > 59) return null;
    const offset = m[7] === undefined ? 0 : (m[7] === "-" ? -1 : 1) * (Number(m[8]) * 60 + Number(m[9])) * 60_000;
    return Date.UTC(year, month - 1, day, hour, minute, second) - offset;
  }
  if (RFC3339.test(text)) {
    const at = Date.parse(text);
    return Number.isFinite(at) ? at : null;
  }
  return null;
}
