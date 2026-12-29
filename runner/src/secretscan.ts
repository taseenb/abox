// imported, not read from a path: the module may be bundled (the e2e harness's agentd.mjs)
import shipped from "./secret-rules.json" with { type: "json" };

/**
 * Same rules file as cli/internal/secret/rules.go. A rule runs only when one of its keywords is in the text (ASCII case
 * folded). Go runs it on windows around its keywords, this on the whole text; the shared vectors
 * (cli/testdata/secret-vectors.json) prove both answer alike.
 */

interface Requirements {
  min_digits?: number;
  min_uppercase?: number;
  min_lowercase?: number;
  min_special_chars?: number;
  special_chars?: string;
  ignore_if_contains?: string[];
  luhn?: boolean;
}

interface RuleData {
  id: string;
  go: string;
  js: string;
  keywords?: string[];
  reach?: number;
  group?: number;
  entropy?: number;
  requires?: Requirements;
  shape?: boolean;
}

interface RulesFile {
  placeholders: string[];
  rules: RuleData[];
}

interface Rule {
  data: RuleData;
  re: RegExp;
  group: number;
  keywords: number[];
}

interface RuleSet {
  rules: Rule[];
  placeholders: string[];
  keywords: string[];
  first2: Uint8Array;
  byPrefix: Map<number, number[]>;
}

function compileRule(data: RuleData): RegExp {
  return new RegExp(data.js, "gdu");
}

function compileRules(file: RulesFile): RuleSet {
  const set: RuleSet = {
    rules: [],
    placeholders: file.placeholders.map(asciiLower),
    keywords: [],
    first2: new Uint8Array(1 << 14),
    byPrefix: new Map(),
  };
  const index = new Map<string, number>();
  for (const data of file.rules) {
    const rule: Rule = { data, re: compileRule(data), group: data.group ?? 0, keywords: [] };
    for (const k of data.keywords ?? []) {
      let i = index.get(k);
      if (i === undefined) {
        i = set.keywords.length;
        index.set(k, i);
        set.keywords.push(k);
        set.first2[(k.charCodeAt(0) << 7) | k.charCodeAt(1)] = 1;
        const p = key3(k.charCodeAt(0), k.charCodeAt(1), k.charCodeAt(2));
        const list = set.byPrefix.get(p);
        if (list) list.push(i);
        else set.byPrefix.set(p, [i]);
      }
      rule.keywords.push(i);
    }
    set.rules.push(rule);
  }
  return set;
}

let loaded: RuleSet | undefined;

export function defaultRules(): RuleSet {
  loaded ??= compileRules(shipped as unknown as RulesFile);
  return loaded;
}

function key3(a: number, b: number, c: number): number {
  return (a << 16) | (b << 8) | c;
}

function lowerCode(c: number): number {
  return c >= 65 && c <= 90 ? c + 32 : c;
}

/** A-Z folded only, as Go's asciiLower. */
function asciiLower(s: string): string {
  return s.replace(/[A-Z]+/g, (x) => x.toLowerCase());
}

function present(set: RuleSet, text: string): Uint8Array {
  const found = new Uint8Array(set.keywords.length);
  const n = text.length;
  for (let i = 0; i + 2 < n; i++) {
    const a = lowerCode(text.charCodeAt(i));
    const b = lowerCode(text.charCodeAt(i + 1));
    if (a >= 0x80 || b >= 0x80 || !set.first2[(a << 7) | b]) continue;
    const c = lowerCode(text.charCodeAt(i + 2));
    if (c >= 0x80) continue;
    const list = set.byPrefix.get(key3(a, b, c));
    if (!list) continue;
    for (const k of list) {
      if (found[k]) continue;
      const kw = set.keywords[k]!;
      if (i + kw.length > n) continue;
      let j = 3;
      while (j < kw.length && lowerCode(text.charCodeAt(i + j)) === kw.charCodeAt(j)) j++;
      if (j === kw.length) found[k] = 1;
    }
  }
  return found;
}

function runs(rule: Rule, found: Uint8Array): boolean {
  return rule.keywords.length === 0 || rule.keywords.some((k) => found[k] === 1);
}

function entropy(secret: string): number {
  const bytes = Buffer.from(secret, "utf8");
  if (bytes.length === 0) return 0;
  const counts = new Array<number>(256).fill(0);
  for (const b of bytes) counts[b] = (counts[b] ?? 0) + 1;
  let h = 0;
  for (const c of counts) {
    if (c > 0) {
      const p = c / bytes.length;
      h -= p * Math.log2(p);
    }
  }
  return h;
}

const DEFAULT_SPECIAL = "!@#$%^&*()_+-=[]{}|;:'\",.<>?/\\`~";

function luhn(s: string): boolean {
  const d: number[] = [];
  for (const c of s) {
    if (c === " " || c === "-") continue;
    if (c < "0" || c > "9" || d.length === 19) return false;
    d.push(c.charCodeAt(0) - 48);
  }
  if (d.length < 13) return false;
  let sum = 0;
  for (let i = 0; i < d.length; i++) {
    let x = d[d.length - 1 - i]!;
    if (i % 2 === 1) {
      x *= 2;
      if (x > 9) x -= 9;
    }
    sum += x;
  }
  return sum % 10 === 0;
}

function holds(q: Requirements, secret: string): boolean {
  const low = secret.toLowerCase();
  for (const w of q.ignore_if_contains ?? []) if (low.includes(w.toLowerCase())) return false;
  if (q.luhn && !luhn(secret)) return false;
  const special = q.special_chars || DEFAULT_SPECIAL;
  let digits = 0;
  let upper = 0;
  let lower = 0;
  let other = 0;
  for (const c of secret) {
    if (/\p{Nd}/u.test(c)) digits++;
    else if (/\p{Lu}/u.test(c)) upper++;
    else if (/\p{Ll}/u.test(c)) lower++;
    else if (special.includes(c)) other++;
  }
  return (
    digits >= (q.min_digits ?? 0) &&
    upper >= (q.min_uppercase ?? 0) &&
    lower >= (q.min_lowercase ?? 0) &&
    other >= (q.min_special_chars ?? 0)
  );
}

/** Entropy, requirements, no placeholder word in the match or across its edges (Go's valid). */
function valid(set: RuleSet, rule: Rule, text: string, m: RegExpExecArray): boolean {
  const at = m.indices?.[rule.group];
  const secret = at ? text.slice(at[0], at[1]) : "";
  const min = rule.data.entropy ?? 0;
  if (min > 0 && entropy(secret) <= min) return false;
  if (rule.data.requires && !holds(rule.data.requires, secret)) return false;
  if (!at) return true;
  const lo = Math.max(at[0] - 1, 0);
  const low = asciiLower(text.slice(lo, at[1] + 1));
  return !set.placeholders.some((w) => overlaps(low, w, at[0] - lo, at[1] - lo));
}

function overlaps(s: string, w: string, a: number, b: number): boolean {
  for (let i = s.indexOf(w); i >= 0; i = s.indexOf(w, i + 1)) {
    if (i < b && i + w.length > a) return true;
  }
  return false;
}

function first(set: RuleSet, rule: Rule, text: string): boolean {
  for (const m of text.matchAll(rule.re)) {
    if (valid(set, rule, text, m)) return true;
  }
  return false;
}

export function findsSecret(text: string, set: RuleSet = defaultRules()): boolean {
  const found = present(set, text);
  return set.rules.some((rule) => runs(rule, found) && first(set, rule, text));
}

export function ruleFinds(set: RuleSet, id: string, text: string): boolean {
  const rule = set.rules.find((r) => r.data.id === id);
  if (!rule) throw new Error(`no rule ${id}`);
  return runs(rule, present(set, text)) && first(set, rule, text);
}

/** Every match of abox's own shapes is masked too, placeholder or not. */
export function secretSpans(text: string, set: RuleSet = defaultRules()): Array<[number, number]> {
  const found = present(set, text);
  const spans: Array<[number, number]> = [];
  for (const rule of set.rules) {
    if (!runs(rule, found)) continue;
    for (const m of text.matchAll(rule.re)) {
      if (!rule.data.shape && !valid(set, rule, text, m)) continue;
      const at = m.indices?.[rule.group] ?? m.indices?.[0];
      if (at && at[1] > at[0]) spans.push([at[0], at[1]]);
    }
  }
  return spans;
}

export function maskSpans(text: string, spans: Array<[number, number]>, mark: string): string {
  if (spans.length === 0) return text;
  const sorted = [...spans].sort((x, y) => x[0] - y[0]);
  let out = "";
  let at = 0;
  let cur = sorted[0]!;
  for (const s of sorted.slice(1)) {
    if (s[0] <= cur[1]) cur = [cur[0], Math.max(cur[1], s[1])];
    else {
      out += text.slice(at, cur[0]) + mark;
      at = cur[1];
      cur = s;
    }
  }
  return out + text.slice(at, cur[0]) + mark + text.slice(cur[1]);
}
