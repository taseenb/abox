// JSON as the core's Go keeps it: key order kept (a repeated key keeps its first place, last value), numbers' text
// kept, printed as `jq .` does. The rendered files must be the Go's bytes (cli/testdata/render), which JSON.parse and
// JSON.stringify do not give.

export class Num {
  readonly text: string;
  constructor(text: string) {
    this.text = text;
  }
}

export type Value = null | boolean | string | Num | Value[] | Obj;
export type Obj = Map<string, Value>;

export function isObj(v: unknown): v is Obj {
  return v instanceof Map;
}

// field: v's key when v is an object (else undefined, as the Go's nil).
export function field(v: Value | undefined, key: string): Value | undefined {
  return isObj(v) ? v.get(key) : undefined;
}

export function parse(text: string): Value {
  let i = 0;
  const fail = (what: string): never => {
    throw new Error(`${what} at offset ${i}`);
  };
  const blank = () => {
    while (i < text.length && " \t\n\r".includes(text[i] as string)) i++;
  };
  const value = (): Value => {
    blank();
    const c = text[i];
    if (c === "{") {
      i++;
      const obj: Obj = new Map();
      blank();
      if (text[i] === "}") {
        i++;
        return obj;
      }
      for (;;) {
        blank();
        if (text[i] !== '"') fail("an object key that is not a string");
        const key = string();
        blank();
        if (text[i] !== ":") fail("no colon");
        i++;
        obj.set(key, value());
        blank();
        if (text[i] === ",") {
          i++;
          continue;
        }
        if (text[i] === "}") {
          i++;
          return obj;
        }
        fail("an unclosed object");
      }
    }
    if (c === "[") {
      i++;
      const list: Value[] = [];
      blank();
      if (text[i] === "]") {
        i++;
        return list;
      }
      for (;;) {
        list.push(value());
        blank();
        if (text[i] === ",") {
          i++;
          continue;
        }
        if (text[i] === "]") {
          i++;
          return list;
        }
        fail("an unclosed list");
      }
    }
    if (c === '"') return string();
    for (const [word, v] of [["true", true], ["false", false], ["null", null]] as const) {
      if (text.startsWith(word, i)) {
        i += word.length;
        return v;
      }
    }
    const m = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/.exec(text.slice(i));
    if (!m) return fail("not a JSON value");
    i += m[0].length;
    return new Num(m[0]);
  };
  const string = (): string => {
    const start = i;
    i++;
    while (i < text.length && text[i] !== '"') i += text[i] === "\\" ? 2 : 1;
    if (i >= text.length) fail("an unclosed string");
    i++;
    return JSON.parse(text.slice(start, i)) as string;
  };
  const out = value();
  blank();
  if (i < text.length) fail("more than one JSON value");
  return out;
}

// quote: a string as jq writes it (box.Quote): C0 controls and DEL as \u00xx, `/`, `<` and U+2028 as they are.
function quote(s: string): string {
  let out = '"';
  for (const ch of s) {
    const c = ch.codePointAt(0) as number;
    if (ch === '"' || ch === "\\") out += "\\" + ch;
    else if (ch === "\b") out += "\\b";
    else if (ch === "\f") out += "\\f";
    else if (ch === "\n") out += "\\n";
    else if (ch === "\r") out += "\\r";
    else if (ch === "\t") out += "\\t";
    else if (c < 0x20 || c === 0x7f) out += "\\u" + c.toString(16).padStart(4, "0");
    else out += ch;
  }
  return out + '"';
}

// format: box.Format (two-space indent, a newline at the end).
export function format(v: Value): string {
  return write(v, 0) + "\n";
}

function write(v: Value, depth: number): string {
  const pad = (d: number) => "\n" + "  ".repeat(d);
  if (v === null) return "null";
  if (typeof v === "boolean") return v ? "true" : "false";
  if (typeof v === "string") return quote(v);
  if (v instanceof Num) return v.text;
  if (Array.isArray(v)) {
    if (v.length === 0) return "[]";
    return "[" + v.map((e) => pad(depth + 1) + write(e, depth + 1)).join(",") + pad(depth) + "]";
  }
  if (v.size === 0) return "{}";
  return "{" + [...v].map(([k, e]) => pad(depth + 1) + quote(k) + ": " + write(e, depth + 1)).join(",") + pad(depth) + "}";
}

// stripJSONC: comments (outside strings) and trailing commas removed (box.StripJSONC).
export function stripJSONC(data: string): string {
  let out = "";
  let inString = false;
  let escaped = false;
  for (let i = 0; i < data.length; i++) {
    const c = data[i] as string;
    if (inString) {
      out += c;
      if (escaped) escaped = false;
      else if (c === "\\") escaped = true;
      else if (c === '"') inString = false;
    } else if (c === '"') {
      inString = true;
      out += c;
    } else if (c === "/" && data[i + 1] === "/") {
      while (i < data.length && data[i] !== "\n") i++;
      if (i < data.length) out += "\n";
    } else if (c === "/" && data[i + 1] === "*") {
      i += 2;
      while (i + 1 < data.length && !(data[i] === "*" && data[i + 1] === "/")) i++;
      i++;
    } else if (c === ",") {
      const j = skipBlanks(data, i + 1);
      if (j < data.length && (data[j] === "}" || data[j] === "]")) continue;
      out += c;
    } else out += c;
  }
  return out;
}

function skipBlanks(data: string, i: number): number {
  while (i < data.length) {
    const c = data[i];
    if (c === " " || c === "\t" || c === "\n" || c === "\r") i++;
    else if (c === "/" && data[i + 1] === "/") {
      while (i < data.length && data[i] !== "\n") i++;
    } else if (c === "/" && data[i + 1] === "*") {
      i += 2;
      while (i + 1 < data.length && !(data[i] === "*" && data[i + 1] === "/")) i++;
      i += 2;
    } else return i;
  }
  return i;
}
