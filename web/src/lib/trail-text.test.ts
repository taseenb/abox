import type { TrailRecord } from "@api/types";
import { describe, expect, it } from "vitest";

import { agentName, fieldLabel, fieldValue, foldCase, highlightParts, numberField, stageValueText, textField, TRAIL_KINDS } from "./trail-text";

const record = (n: number): TrailRecord => ({ v: 1, ts: "2026-11-10T10:00:00Z", run_id: "r", source: "github", thread: "a/b#1", repo: "a/b", session: "ses_1", parent: null, agent: "lead", n, kind: "assistant" });

describe("stageValueText and the field readers", () => {
  it("writes any ledger value as one line", () => {
    expect(stageValueText("text")).toBe("text");
    expect(stageValueText(3)).toBe("3");
    expect(stageValueText(false)).toBe("false");
    expect(stageValueText(null)).toBe("null");
    expect(stageValueText({ a: [1, "b"] })).toBe('{"a":[1,"b"]}');
  });
  it("reads a field of a record only when it has the right type", () => {
    const r = { ...record(1), preview: "hi", tool_calls: 2, odd: { x: 1 } };
    expect(textField(r, "preview")).toBe("hi");
    expect(textField(r, "tool_calls")).toBeNull();
    expect(textField(r, "missing")).toBeNull();
    expect(numberField(r, "tool_calls")).toBe(2);
    expect(numberField(r, "preview")).toBeNull();
    expect(numberField({ ...r, tool_calls: Number.NaN }, "tool_calls")).toBeNull();
  });
});

describe("highlightParts", () => {
  it("marks the words of the query, case-insensitively, and keeps the original text", () => {
    const parts = highlightParts("Tests FAILED in the test suite", "test failed");
    expect(parts.map((p) => p.text).join("")).toBe("Tests FAILED in the test suite");
    expect(parts.filter((p) => p.match).map((p) => p.text)).toEqual(["Test", "FAILED", "test"]);
  });
  it("prefers the longest word where two overlap", () => {
    expect(highlightParts("authentication", "auth authentication").filter((p) => p.match).map((p) => p.text)).toEqual(["authentication"]);
  });
  it("returns the text whole for no query, no match, or no text", () => {
    expect(highlightParts("hello", "")).toEqual([{ text: "hello", match: false }]);
    expect(highlightParts("hello", "zzz")).toEqual([{ text: "hello", match: false }]);
    expect(highlightParts("", "a")).toEqual([{ text: "", match: false }]);
  });
  it("marks the right text after a character whose lower case is longer (the Turkish dotted capital I)", () => {
    const parts = highlightParts("İİİ error found here", "error");
    expect(parts.filter((p) => p.match).map((p) => p.text)).toEqual(["error"]);
    expect(parts.map((p) => p.text).join("")).toBe("İİİ error found here");
  });
  it("keeps every part of the text, whatever the case-folding does to it", () => {
    for (const text of ["İstanbul ERROR İ", "ǅ ERROR ß", "😀 Error 😀 İ error"]) {
      expect(highlightParts(text, "error").map((p) => p.text).join("")).toBe(text);
      expect(foldCase(text)).toHaveLength(text.length);
    }
  });
  it("treats regular-expression characters as plain text", () => {
    const matched = highlightParts("a.b (c) [d] *", ".* ( [").filter((p) => p.match).map((p) => p.text);
    expect(matched).toEqual(["(", "["]); // ".*" is not in the text: it is not a pattern that matches "a.b"
  });
});

describe("agentName", () => {
  it("is the record's agent when that is text, and 'session' for anything else (an agent's account can write the file)", () => {
    expect(agentName(record(1))).toBe("lead");
    for (const agent of [undefined, null, "", 5, {}, [{}], ["lead"], true]) {
      expect(agentName({ ...record(1), agent } as unknown as TrailRecord)).toBe("session");
    }
  });
});

describe("TRAIL_KINDS", () => {
  it("names each kind once", () => {
    const kinds = TRAIL_KINDS.map(([kind]) => kind);
    expect(new Set(kinds).size).toBe(kinds.length);
  });
});

describe("a ledger field as a person reads it", () => {
  it("writes the key in words and formats the known values; anything else stays as stored", () => {
    expect([fieldLabel("cost_usd"), fieldLabel("re_triage"), fieldLabel("plan")]).toEqual(["cost", "re triage", "plan"]);
    expect(fieldValue("plan", ["Read the failing code path", "Write a failing test"])).toEqual(["Read the failing code path", "Write a failing test"]);
    expect(fieldValue("tokens", { input: 96004, output: 9508 })).toBe("96K in · 10K out");
    expect(fieldValue("cost_usd", 0.04508)).toBe("$0.05");
    expect(fieldValue("confidence", 0.833152)).toBe("83%");
    expect([fieldValue("re_triage", false), fieldValue("ok", true)]).toEqual(["no", "yes"]);
    expect(fieldValue("trigger", { ref: "1808402", author: "bob" })).toBe("ref 1808402 · author bob");
    expect(fieldValue("issue", 42)).toBe("42");
    expect(fieldValue("deep", { a: { b: 1 } })).toBe(stageValueText({ a: { b: 1 } }));
  });
});
