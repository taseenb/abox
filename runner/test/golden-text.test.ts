/** The e2e goldens' text (golden-text.ts): no two recordings read the same, and a difference is easy to find. */
import assert from "node:assert/strict";
import { test } from "node:test";

import { difference, labelLines, readGoldens, renderRecording, writeGoldens } from "./golden-text.js";

const label = (line: string) => ({ body: JSON.parse(line.replace(/^\S+ \S+ \S+ \S+ /, "")) as unknown, method: "POST", path: "/repos/o/r/labels", status: 201 });
const LABELS = labelLines("o/r").map(label);
const recording = (over: Partial<Parameters<typeof renderRecording>[0]>) => renderRecording({ ledger: [], writes: [], pushes: [], status: null, ...over });

test("each event is a line", () => {
  const text = recording({
    ledger: [{ run_id: "<run-1>", stage: "run_started", thread: "o/r#1" }, { outcome: "a b", run_id: "", stage: "control", thread: "o/r#1" }, { stage: "step" }],
    writes: [...LABELS, { method: "DELETE", path: "/x", status: 204 }, { body: { body: "one\ntwo" }, method: "POST", path: "/y", status: 201 }],
    pushes: [{ ref: "refs/heads/main", subject: "a first commit", tree: "a641" }],
    status: { state: "idle" },
  });
  assert.deepEqual(text.split("\n"), [
    "L run_started <run-1> o/r#1",
    'L control "" o/r#1 "a b"',
    'L {"stage":"step"}',
    "W labels of o/r",
    "W DELETE /x 204",
    'W POST /y 201 {"body":"one\\ntwo"}',
    "P refs/heads/main a641 a first commit",
    'S {"state":"idle"}',
  ]);
});

test("recordings that differ in one value read differently", () => {
  const write = { method: "POST", path: "/x", status: 201 };
  const line = { run_id: "r", stage: "s", thread: "t" };
  const texts = [
    ...[write, { ...write, status: "201" }, { ...write, status: 200 }, { ...write, body: null }, { ...write, body: "null" }, { ...write, extra: 1 }].map((one) => recording({ writes: [one] })),
    ...[line, { ...line, thread: null }, { ...line, thread: "null" }, { ...line, outcome: "" }, { run_id: "r", stage: "s" }].map((one) => recording({ ledger: [one] })),
    // the five labels are named only when all five are made, as they are known, in their order
    ...[LABELS, LABELS.slice(1), [...LABELS].reverse(), LABELS.map((one, i) => (i === 4 ? { ...one, status: 200 } : one))].map((writes) => recording({ writes })),
  ];
  assert.equal(new Set(texts).size, texts.length);
  assert.equal(texts.filter((text) => text.includes("W labels of")).length, 1);
});

test("a golden file keeps each case's recording, and says an equal one once", () => {
  const goldens = new Map([["T1: a", "L x\nS null"], ["T2: b", "S {}"], ["T3: c", "L x\nS null"]]);
  const text = writeGoldens(goldens);
  assert.equal(text, "## T1: a\nL x\nS null\n\n## T2: b\nS {}\n\n## T3: c\nsame as: T1: a\n");
  assert.deepEqual(readGoldens(text), goldens);
  assert.equal(readGoldens("").size, 0);
});

test("a difference names the line and shows where a long one changed", () => {
  const long = `W POST /x 201 {"body":"${"a ".repeat(200)}`;
  assert.equal(difference("L a\nL b\nS {}", "L a\nL c\nS {}"), "line 2:\n- L b\n+ L c");
  assert.equal(difference("L a\nS {}", "L a\nL new\nS {}"), "line 2:\n+ L new");
  assert.equal(difference("L a\nL b\nS 1", "L b\nS 2"), "line 1:\n- L a\nline 3:\n- S 1\n+ S 2");
  const shown = difference(`${long}one"}`, `${long}two"}`).split("\n");
  assert.deepEqual(shown.map((line) => line.slice(0, 3)), ["lin", "- …", "+ …"]);
  assert.ok(shown[1]?.endsWith('one"}') && shown[2]?.endsWith('two"}') && shown.every((line) => line.length < 100), shown.join("\n"));
});
