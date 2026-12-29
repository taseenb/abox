// OpenCode's lead transcripts as agent-harness@1's messages (src/adapter.ts `messageOf`), moved with their fixtures from
// the core's review tests. The core counts review rounds on the neutral messages (recorded once from these
// files through this adapter: runner/test/fixtures/review/); here, each transcript's subagent calls and background
// reports keep what the core reads: the call's name, state, input, child session and reply text, a report's text.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";

import { messageOf } from "../src/adapter.ts";
import type { SessionMessageInfo } from "../src/client.ts";

type Raw = Record<string, any>;
const DIR = new URL("./fixtures/review/", import.meta.url);
const NAMES = readdirSync(DIR).filter((name) => name.endsWith(".json")).sort();
const fixture = (name: string): { sessions: Array<{ id: string; agent: string | null }>; lead: Raw[] } =>
  JSON.parse(readFileSync(new URL(name, DIR), "utf8"));
const neutral = (lead: Raw[]) => lead.map((m) => messageOf(m as SessionMessageInfo, "ses_lead"));

test("every fixture is read: ten transcripts, one message for each of OpenCode's", () => {
  assert.equal(NAMES.length, 10, NAMES.join(","));
  for (const name of NAMES) {
    const { lead } = fixture(name);
    const messages = neutral(lead);
    assert.equal(messages.length, lead.length, name);
    assert.deepEqual(messages.map((m) => m.id), lead.map((m) => m.id), name);
    assert.ok(messages.every((m) => m.session === "ses_lead"), name);
  }
});

test("a subagent part is a subagent call: its state, input, child session and reply text, in order", () => {
  let seen = 0;
  for (const name of NAMES) {
    const { lead } = fixture(name);
    const messages = neutral(lead);
    lead.forEach((raw, i) => {
      const parts = raw.type === "assistant" ? (raw.content as Raw[]).filter((p) => p.type === "tool") : [];
      const calls = messages[i]!.tools;
      assert.equal(calls.length, parts.length, `${name} #${i}`);
      parts.forEach((part, j) => {
        const call = calls[j]!;
        seen += 1;
        assert.equal(call.name, part.name, name);
        assert.equal(call.status, part.state.status, name);
        assert.deepEqual(call.input, part.state.input, name);
        assert.equal(call.child, part.state.metadata?.sessionID ?? null, name);
        assert.deepEqual(call.output.map((c) => c.text), (part.state.content ?? []).map((c: Raw) => c.text ?? null), name);
      });
    });
  }
  assert.equal(seen, 25);
});

test("a background report is a synthetic message whose text is the report, verbatim", () => {
  let reports = 0;
  for (const name of NAMES.filter((n) => n.startsWith("background-"))) {
    const { lead } = fixture(name);
    const messages = neutral(lead);
    lead.forEach((raw, i) => {
      if (raw.type !== "synthetic") return;
      reports += 1;
      assert.equal(messages[i]!.kind, "synthetic", name);
      assert.equal(messages[i]!.text, raw.text, name);
      assert.match(messages[i]!.text, /^<background-result kind="subagent" sessionID="ses_[^"]+" state="completed"/);
    });
  }
  assert.equal(reports, 6);
});

test("the shapes the core tells apart: an inline reply, a reply still running, a background notice", () => {
  const inline = neutral(fixture("one-round.json").lead).flatMap((m) => m.tools).find((c) => (c.input as Raw).agent === "reviewer")!;
  assert.equal(inline.status, "completed");
  assert.match(inline.output[0]!.text!, /^<subagent sessionID="ses_[^"]+" state="completed">\n/);
  assert.equal(inline.child, /sessionID="([^"]+)"/.exec(inline.output[0]!.text!)?.[1]);

  const running = neutral(fixture("reviewer-running.json").lead).flatMap((m) => m.tools).find((c) => (c.input as Raw).agent === "reviewer")!;
  assert.deepEqual([running.status, running.output, running.child], ["running", [], null]);

  const f = fixture("background-running.json");
  const notice = neutral(f.lead).flatMap((m) => m.tools)[0]!;
  const reviewer = f.sessions.find((s) => s.agent === "reviewer")!.id;
  assert.deepEqual([notice.status, notice.child], ["completed", reviewer]);
  assert.match(notice.output[0]!.text!, new RegExp(`working in the background \\(sessionID: ${reviewer}\\)`));
});
