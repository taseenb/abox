import { test } from "node:test";
import assert from "node:assert/strict";

import { overrideProblemText, resolveOverride } from "../src/override.js";
import { parseOverride } from "../src/grammar.js";

const LEAD = { providerID: "p", id: "m", variant: "low" };

test("no key on the command's line: no override (text further down never counts)", () => {
  assert.deepEqual(parseOverride("please add it"), { kind: "none" });
  assert.deepEqual(parseOverride(""), { kind: "none" });
  assert.deepEqual(parseOverride("fix it\nmodel=p/x is what I'd use"), { kind: "none" });
  assert.deepEqual(parseOverride("a remodel=p/x or Variant=high or model:p/x"), { kind: "none" }, "a key is a whole token");
});

test("model= and variant= anywhere on the command's line, one each", () => {
  assert.deepEqual(parseOverride("model=openrouter/meta-llama/llama-3:free please"), { kind: "set", model: "openrouter/meta-llama/llama-3:free" });
  assert.deepEqual(parseOverride("fix the flag model=p/x#high"), { kind: "set", model: "p/x#high" });
  assert.deepEqual(parseOverride("variant=max fix it"), { kind: "set", variant: "max" });
  assert.deepEqual(parseOverride("model=p/x variant=high"), { kind: "set", model: "p/x", variant: "high" });
});

test("refused: a malformed value, a key twice, a variant given twice, an empty value; the bad value is never echoed", () => {
  const cases: Array<[string, RegExp]> = [
    ["model=nope", /`model=` takes provider\/model or provider\/model#variant/],
    ["model=p/x`rm -rf` go", /`model=` takes/],
    ["model=@someone/x", /`model=` takes/],
    ["model=", /`model=` takes/],
    ["variant=$(id)", /`variant=` takes/],
    ["variant=", /`variant=` takes/],
    ["model=p/x model=p/y", /`model=` once/],
    ["variant=a variant=b", /`variant=` once/],
    ["model=p/x#high variant=low", /the variant once/],
    [`model=p/${"x".repeat(300)}`, /`model=` takes/],
  ];
  for (const [message, want] of cases) {
    const parsed = parseOverride(message);
    assert.equal(parsed.kind, "refused", message);
    if (parsed.kind !== "refused") continue;
    assert.match(parsed.text, want, message);
    assert.doesNotMatch(parsed.text, /rm -rf|\$\(id\)|@someone|nope/, "the value is not repeated");
  }
});

test("resolve: a model alone, a variant alone (the lead's model), both", () => {
  assert.equal(resolveOverride({ model: "a/b" }, LEAD), "a/b");
  assert.equal(resolveOverride({ model: "a/b#x" }, LEAD), "a/b#x");
  assert.equal(resolveOverride({ variant: "high" }, LEAD), "p/m#high");
  assert.equal(resolveOverride({ model: "a/b", variant: "high" }, LEAD), "a/b#high");
});

test("a harness's problem: named with the reference, its detail on one line, nothing started", () => {
  const text = overrideProblemText("a/b#x", "the model a/b has no variant x\n@team", "/abox");
  assert.match(text, /The model override `a\/b#x` cannot be used/);
  assert.match(text, /nothing was started/);
  assert.match(text, /comment `\/abox` again/);
  assert.doesNotMatch(text, /\n@team/);
});
