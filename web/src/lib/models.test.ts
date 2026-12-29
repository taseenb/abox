import { describe, expect, it } from "vitest";

import type { OpModel } from "@api/types";

import { CATALOG, MODELS } from "@/test-settings";

import { changeList, keyNeeded, savedText, setArgs, SLOTS, slotView, stage, targetOf, type Change, type Staged } from "./models";

const model = (ref: string) => CATALOG.models.find((m) => m.ref === ref)!;
const provider = (id: string) => CATALOG.providers.find((p) => p.id === id);
const staged = (ref: string, variant = ""): Staged => ({ ref: variant === "" ? ref : `${ref}#${variant}`, model: model(ref), provider: provider(model(ref).provider) });
const saved = MODELS.models[0] as OpModel;
const result = { target: "default" as const, ref: "groq/openai/gpt-oss-20b", found: true, price: "", key_sealed: true, applied: true };

describe("the rows", () => {
  it("are the default, the small model, the abox agent's, then the roles as abox model lists them", () => {
    expect(SLOTS).toEqual(["default", "small", "abox", "triage", "lead", "builder", "reviewer", "explorer"]);
    expect(targetOf("small")).toEqual({ target: "small" });
    expect(targetOf("abox")).toEqual({ target: "abox" });
    expect(targetOf("lead")).toEqual({ target: "role", role: "lead" });
  });

  it("show the staged change over the saved model, and the box's words for a model it could not price", () => {
    expect(slotView("default", saved, undefined)).toMatchObject({ ref: "deepseek/deepseek-flash#max", staged: false, price: "0.15/0.6", priced: true, key: "sealed" });
    expect(slotView("default", { ...saved, key_sealed: false, sign_in: true }, undefined).key).toBe("sign-in");
    expect(slotView("default", { ...saved, input: undefined, output: undefined, price: "not found" }, undefined)).toMatchObject({ price: "not found", priced: false });
    expect(slotView("default", saved, staged("groq/allam-2-7b", "high"))).toMatchObject({ ref: "groq/allam-2-7b#high", staged: true, price: "no price", priced: false, key: "no key" });
    expect(slotView("lead", undefined, { ref: null })).toMatchObject({ ref: null, staged: true, key: null });
    expect(slotView("lead", undefined, undefined)).toMatchObject({ ref: null, staged: false });
  });
});

describe("staging", () => {
  it("keeps a change only while it differs from what the box has", () => {
    let changes = stage({}, "lead", staged("deepseek/deepseek-v4-pro"), undefined);
    expect(Object.keys(changes)).toEqual(["lead"]);
    changes = stage(changes, "default", staged("deepseek/deepseek-flash", "max"), saved);
    expect(Object.keys(changes)).toEqual(["lead"]);
    changes = stage(changes, "lead", { ref: null }, undefined);
    expect(changes).toEqual({});
    changes = stage(changes, "reviewer", { ref: null }, MODELS.models[1]);
    expect(changes).toEqual({ reviewer: { ref: null } });
    expect(stage(changes, "reviewer", null, MODELS.models[1])).toEqual({});
  });

  it("lists the changes in the page's order, each with the model it replaces", () => {
    const changes = { reviewer: { ref: null }, small: staged("deepseek/deepseek-v4-pro") };
    const list = changeList(changes, (slot) => MODELS.models.find((m) => m.kind === (slot === "reviewer" ? "role reviewer" : slot)));
    expect(list.map((change) => [change.slot, change.was?.ref ?? null, change.now.ref])).toEqual([
      ["small", null, "deepseek/deepseek-v4-pro"],
      ["reviewer", "anthropic/claude-haiku-5-5", null],
    ]);
    expect(setArgs(list[0]!)).toEqual({ target: "small", ref: "deepseek/deepseek-v4-pro" });
    expect(setArgs(list[1]!)).toEqual({ target: "role", role: "reviewer", clear: true });
  });

  it("asks for a key only for a provider with neither a key nor the harness's sign-in", () => {
    expect(keyNeeded(staged("groq/openai/gpt-oss-20b"))).toBe("groq");
    expect(keyNeeded(staged("deepseek/deepseek-flash"))).toBeNull();
    expect(keyNeeded({ ...staged("groq/openai/gpt-oss-20b"), provider: { ...provider("groq")!, sign_in: true } })).toBeNull();
    expect(keyNeeded({ ref: null })).toBeNull();
  });
});

describe("a saved change's sentence", () => {
  const change = (now: Staged, slot: Change["slot"] = "default"): Change => ({ slot, was: undefined, now });
  it("is the CLI's: set, cleared, set without a key, or set but not applied", () => {
    expect(savedText(change(staged("groq/openai/gpt-oss-20b")), result)).toEqual({ variant: "info", text: "The default model is now groq/openai/gpt-oss-20b." });
    expect(savedText(change({ ref: null }, "small"), result).text).toBe("The small model is cleared.");
    expect(savedText(change({ ref: null }, "lead"), result).text).toBe("The lead role uses the default model again.");
    expect(savedText(change({ ref: null }, "abox"), result).text).toBe("The abox agent uses the default model again.");
    expect(savedText(change(staged("groq/openai/gpt-oss-20b"), "abox"), result).text).toBe("The abox agent is now groq/openai/gpt-oss-20b.");
    expect(savedText(change(staged("groq/openai/gpt-oss-20b")), { ...result, key_sealed: false })).toEqual({
      variant: "warning",
      text: "The default model is now groq/openai/gpt-oss-20b, but its provider has no key yet. Add the key under Providers.",
    });
    // the harness's own sign-in runs it: no key is missing
    const signIn = { ...staged("groq/openai/gpt-oss-20b"), provider: { ...provider("groq")!, sign_in: true } };
    expect(savedText(change(signIn), { ...result, key_sealed: false }).variant).toBe("info");
    expect(savedText(change(staged("groq/openai/gpt-oss-20b")), { ...result, applied: false }).text).toBe(
      "The default model is now groq/openai/gpt-oss-20b, but the box's configuration was not applied. Run sudo abox config sync on the box.",
    );
  });
});
