import { describe, expect, it } from "vitest";

import { CATALOG } from "@/test-settings";

import { contextText, filterPage, keyed, namesModel, NO_FILTER, priceShort, priceText, splitRef, withVariant } from "./catalog";

const refs = (filter: Partial<typeof NO_FILTER>) => filterPage(CATALOG, { ...NO_FILTER, ...filter }).map((model) => model.ref);

describe("the page of the harness's answer", () => {
  it("lists the providers with a key first, then by reference", () => {
    expect(refs({})).toEqual(["deepseek/deepseek-flash", "deepseek/deepseek-v4-pro", "bedrock/claude-x", "groq/allam-2-7b", "groq/openai/gpt-oss-20b"]);
  });

  it("filters on a sealed key, tool use and the input price (an unpriced model passes no price filter)", () => {
    expect(refs({ keyed: true })).toEqual(["deepseek/deepseek-flash", "deepseek/deepseek-v4-pro"]);
    expect(refs({ tools: true })).toEqual(["deepseek/deepseek-flash", "deepseek/deepseek-v4-pro", "groq/openai/gpt-oss-20b"]);
    expect(refs({ maxInput: 0.5 })).toEqual(["deepseek/deepseek-flash", "groq/openai/gpt-oss-20b"]);
  });

  it("knows a block's model by its other reference too (deepseek/flash, configured as deepseek/deepseek-flash)", () => {
    const flash = { ...CATALOG.models.find((model) => model.provider === "deepseek")!, ref: "deepseek/flash", name: "DeepSeek Flash", also: ["deepseek/deepseek-flash"] };
    expect(namesModel(flash, "deepseek/deepseek-flash")).toBe(true);
    expect(namesModel(flash, "deepseek/deepseek-flash#max")).toBe(true);
    expect(namesModel(flash, "deepseek/flash")).toBe(true);
    expect(namesModel(flash, "deepseek/deepseek-v4-pro")).toBe(false);
    expect(namesModel(flash, undefined)).toBe(false);
    expect(namesModel(CATALOG.models.find((model) => model.ref === "deepseek/deepseek-flash")!, "deepseek/deepseek-flash#max")).toBe(true);
  });
});

describe("the catalog's words", () => {
  it("are the CLI's", () => {
    expect(priceText({ input: 0.15, output: 0.6 })).toBe("$0.15 in / $0.6 out per 1M tokens");
    expect(priceText(null)).toBe("no price");
    expect(priceShort({ input: 0.15, output: 0.6 })).toBe("0.15/0.6");
    expect(priceShort(null)).toBe("no price");
    expect([1000000, 2000000, 1048576, 131072, 4096, 999, 1500000, 0, null].map(contextText)).toEqual(["1M", "2M", "1M", "131K", "4K", "999", "1.5M", "", ""]);
    expect(withVariant("deepseek/deepseek-flash", "max")).toBe("deepseek/deepseek-flash#max");
    expect(withVariant("deepseek/deepseek-flash", "")).toBe("deepseek/deepseek-flash");
    expect(splitRef("deepseek/deepseek-flash#max")).toEqual({ model: "deepseek/deepseek-flash", variant: "max" });
    expect(splitRef("groq/openai/gpt-oss-20b")).toEqual({ model: "groq/openai/gpt-oss-20b", variant: "" });
  });
});

describe("a provider's key", () => {
  it("counts the harness's sign-in as a key: no key is asked for, which would move the box to per-token billing", () => {
    const anthropic = { ...CATALOG.providers[0]!, id: "anthropic", key_sealed: false };
    expect(keyed(anthropic)).toBe(false);
    expect(keyed({ ...anthropic, sign_in: true })).toBe(true);
    expect(keyed({ ...anthropic, key_sealed: true })).toBe(true);
    expect(keyed(undefined)).toBe(false);
  });
});
