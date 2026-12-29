// A run's override reaches the builders through abox's plugin (extensions/opencode/config/abox-repo-env.js) as the whole
// reference, `provider/model#variant` included: OpenCode 2.4.1's `subagent` tool reads its `model` input with the
// schema's Model.Ref.parse (read from the pinned binary: "providerID/modelID#variant"), the package the pinned client
// depends on (the runner's devDependency @opencode/schema: the case of extensions/opencode/test/roles.test.ts
// that needs it), so the builder runs the model and the variant.
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";

const ROOT = join(import.meta.dirname, "..", "..");

test("a run's override with a variant reaches a builder's subagent call whole, as OpenCode's subagent input takes it", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-oc-roles-"));
  const saved = process.env.OPENCODE_DB;
  try {
    process.env.OPENCODE_DB = join(dir, "opencode.db");
    const { recordRunModel, runModelsFile } = await import("../../extensions/opencode/src/runmodels.ts");
    recordRunModel(runModelsFile()!, "ses_lead", "q/big#high");
    const text = readFileSync(join(ROOT, "extensions", "opencode", "config", "abox-repo-env.js"), "utf8")
      .replace("__ABOX_AGENT_WORKSPACE__", JSON.stringify(join(dir, "w")))
      .replace("__ABOX_PERSON__", "false")
    .replace("__ABOX_REPO_ENV_DIR__", JSON.stringify(join(dir, "r")))
      .replace("__ABOX_PROXY_ENV_FILE__", JSON.stringify(join(dir, "p")))
      .replace("__ABOX_PROVIDER_ENV_FILE__", JSON.stringify(join(dir, "e")));
    writeFileSync(join(dir, "plugin.mjs"), text);
    const plugin = ((await import(pathToFileURL(join(dir, "plugin.mjs")).href)) as { default: { setup: (ctx: unknown) => Promise<void> } }).default;
    type Inv = { tool: string; sessionID: string; input: Record<string, unknown> };
    let hook: ((inv: Inv) => void) | undefined;
    await plugin.setup({ shell: { hook: async () => {} }, tool: { hook: async (name: string, fn: (inv: Inv) => void) => void (name === "execute.before" && (hook = fn)) } });
    const inv: Inv = { tool: "subagent", sessionID: "ses_lead", input: { agent: "builder", description: "d", prompt: "p" } };
    hook!(inv);
    assert.equal(inv.input.model, "q/big#high", "the reference is passed whole, the variant not dropped");
    const { Model } = (await import("@opencode/schema")) as { Model: { Ref: { parse: (s: string) => Record<string, string> } } };
    assert.deepEqual({ ...Model.Ref.parse(inv.input.model as string) }, { providerID: "q", id: "big", variant: "high" });
  } finally {
    if (saved === undefined) delete process.env.OPENCODE_DB;
    else process.env.OPENCODE_DB = saved;
    rmSync(dir, { recursive: true, force: true });
  }
});
