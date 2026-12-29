// Writes every copy of a file that must also stand somewhere else, because its reader sees only its own folder. Tests
// hold each copy equal to its source. Run it after a change under contracts/, web/kit/, web/public/kit/ or to
// runner/src/extmain.ts: `node scripts/dev/kit.mjs`
import { copyFileSync, mkdirSync, readdirSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";

const ROOT = join(import.meta.dirname, "..", "..");
const AUTHORING = "cli/internal/ext/authoring";

/** Copies `files` from `from` into `to`; `fresh` empties `to` first. */
function kit(from, to, files, fresh = true) {
  if (fresh) rmSync(join(ROOT, to), { recursive: true, force: true });
  for (const file of files) {
    mkdirSync(dirname(join(ROOT, to, file)), { recursive: true });
    copyFileSync(join(ROOT, from, file), join(ROOT, to, file));
  }
  console.log(`${to}: ${files.join(", ")}`);
}

// each official extension's kit: the files of the registry that its program imports (its tests take the rest, the
// fakes and the checks, from contracts/ itself)
const LIB = ["lib/host-error.ts", "lib/listen.ts", "lib/serve.ts"];
const HARNESS = [...["contract.json", "types.ts", "ask.ts", "catalog.ts", "idle.ts", "activity.ts", "handoff.ts", "serve.ts", "pluginconfig.ts"].map((file) => `agent-harness@1/${file}`), ...LIB];
const KIT = {
  github: ["trigger@1/contract.json", "trigger@1/types.ts", "repo-host@1/contract.json", "repo-host@1/types.ts", ...LIB],
  opencode: HARNESS,
  "claude-code": HARNESS,
};
for (const [id, files] of Object.entries(KIT)) kit("contracts", `extensions/${id}/contracts`, files);

// abox's own MCP server runs from the agents' home, where only its folder is placed
kit("contracts", "runner/src/mcp/contracts", ["agent-harness@1/handoff.ts"]);

// the client's embed: each contract's contract.json, and what `abox ext init --provides` writes for the two contracts
// with a template
const contracts = readdirSync(join(ROOT, "contracts")).filter((name) => name.includes("@")).sort();
const TEMPLATES = ["repo-host@1", "trigger@1"];
kit("contracts", `${AUTHORING}/contracts`, [
  ...contracts.map((name) => `${name}/contract.json`),
  ...TEMPLATES.flatMap((name) => ["types.ts", "fake.ts", "check.ts"].map((file) => `${name}/${file}`)),
  ...LIB, "lib/check.ts",
]);
// `abox ext run`'s runner, and the page kit that `abox ext preview` serves
kit("runner/src", `${AUTHORING}/runner`, ["extmain.ts"], false);
kit("web/public/kit", `${AUTHORING}/kit`, ["abox.js", "abox.css", "icons.css", "tokens.css"]);
// the page kit's stub, for a page's tests: `abox ext init --page` writes it into the new folder, and the example has it
const STUB = ["stub.js", "stub.d.ts"];
kit("web/kit", `${AUTHORING}/kit`, STUB, false);
kit("web/public/kit", "examples/page-op/test/kit", ["abox.js"], false);
kit("web/kit", "examples/page-op/test/kit", STUB, false);
