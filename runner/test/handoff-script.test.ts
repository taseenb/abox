// The e2e harness's long-run script (e2e-handoff.ts) over agent-harness@1's fake: the wrapped adapter keeps the point
// and the core's ask and last, and its `session` reports the test's scripted context and handoff (none: the adapter's).
import assert from "node:assert/strict";
import { test } from "node:test";

import { fakeAgentHarness } from "../../contracts/agent-harness@1/fake.ts";
import { type HandoffScript, scriptHandoffs } from "./e2e-handoff.js";

const GOAL = { goal: "Ship it.", done: ["Wrote it."], next: ["Test it."] };

test("scriptHandoffs keeps the point, the ask and last, and reports the scripted context and handoff", async () => {
  const adapter = fakeAgentHarness();
  const side: HandoffScript = { reminder: "turn" };
  scriptHandoffs(adapter, side);
  const s = await adapter.create({ role: "lead", directory: "/w", title: "t", model: "fake/model", handoff: { point: 1000 } });
  assert.deepEqual((await adapter.session({ id: s.id })).context, null);
  side.context = (_s, held) => ({ tokens: held.ask === undefined ? 10 : 2000, window: null });
  side.handoff = (_s, held) => (held.last === true ? GOAL : null);
  assert.deepEqual((await adapter.session({ id: s.id })).context, { tokens: 10, window: null });
  await adapter.handoff({ id: s.id, ask: "limit", last: true });
  assert.deepEqual(side.handoffs?.get(s.id), { point: 1000, ask: "limit", last: true });
  const after = await adapter.session({ id: s.id });
  assert.deepEqual([after.context, after.handoff], [{ tokens: 2000, window: null }, GOAL]);
});
