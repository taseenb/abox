// abox:ext's types (cli/internal/ext/authoring/types/abox-ext.d.ts) as an author uses them: the typecheck (tsc over
// test/) proves an entry whose exports type their own arguments and options is an Entry, and every kind's context has
// the same fields; the test runs it as the runner calls it.
/// <reference path="../../cli/internal/ext/authoring/types/abox-ext.d.ts" />
import type { Check, Ctx, Entry, Hook, Op, Service, TestResult } from "abox:ext";
import assert from "node:assert/strict";
import { test } from "node:test";

// as `abox ext types --for` writes them: a required argument and an option with a default are not optional
type HelloArgs = { name: string; times?: number };
type Options = { greeting: string };

const hello: Op<HelloArgs, Options> = ({ args, options, box }, ctx) => {
  ctx.log(`from ${box.web_origin ?? "the CLI"}`);
  return `${options.greeting || ctx.options.greeting}, ${args.name}`.repeat(args.times ?? 1);
};
const greets: Check<Options> = (ctx) => ctx.options.greeting !== "" || "the greeting is empty";
const beats: Service<Options> = (ctx) => ctx.signal.aborted || ctx.options.greeting;
const backup: Hook<Options> = (ctx) => ctx.args[0] ?? ctx.env.ABOX_HOOK;

// strict mode refuses such an op in Record<string, Op> (its request's args lack name): Entry takes any typed export
const entry: Entry = { ops: { hello }, checks: { greets }, services: { beats }, backup };

// the op named test: a part's fields are typed, so a misspelt one (reject: true) does not typecheck
const tested: Op = (): TestResult => ({ ok: false, token: { ok: false, error: "refused", rejected: true } });

const base = (options: Options): Ctx<Options> => ({ log: () => {}, options, env: { ABOX_HOOK: "backup" }, box: {} });

test("an entry typed with its own arguments and options is an Entry; each kind reads ctx.options", async () => {
  const request = { args: { name: "ada" }, options: { greeting: "hi" }, box: { web_origin: "https://box:8443" } };
  assert.equal(await entry.ops?.hello?.(request, { ...base({ greeting: "hi" }), answer: (whole) => whole }), "hi, ada");
  assert.deepEqual(await tested({ args: {}, options: {}, box: {} }, { ...base({ greeting: "" }), answer: (whole) => whole }),
    { ok: false, token: { ok: false, error: "refused", rejected: true } });
  assert.equal(await entry.checks?.greets?.(base({ greeting: "" })), "the greeting is empty");
  assert.equal(await entry.checks?.greets?.(base({ greeting: "hi" })), true);
  assert.equal(await entry.services?.beats?.({ ...base({ greeting: "hi" }), signal: new AbortController().signal }), "hi");
  assert.equal(await entry.backup?.({ ...base({ greeting: "hi" }), args: [] }), "backup");
});
