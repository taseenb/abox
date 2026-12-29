// hello-world's own test: it imports the entry as the box's runner does and calls ops.hello with a request and a
// context, as `abox ext run DIR op hello` would. Run it with Node's test runner (node --test, which strips the types).
import { test } from "node:test";
import assert from "node:assert/strict";

import { ops } from "../main.ts";

function call(args: Record<string, unknown>, options: Record<string, unknown>) {
  const logged: string[] = [];
  const ctx = { log: (line: string) => void logged.push(line) };
  const hello = ops["hello"];
  assert.ok(hello, "main.ts exports ops.hello");
  // the context's other fields (env, box, secrets) are the runner's; the op reads options and log only
  const result = hello({ args, options, box: {} } as never, ctx as never);
  return { result, logged };
}

test("hello says the greeting to the name, and logs it", () => {
  const { result, logged } = call({ name: "you" }, { greeting: "hello world" });
  assert.deepEqual(result, { message: "hello world, you" });
  assert.deepEqual(logged, ["hello: hello world, you"]);
});

test("hello with no name says the greeting alone", () => {
  assert.deepEqual(call({}, { greeting: "hi" }).result, { message: "hi" });
});
