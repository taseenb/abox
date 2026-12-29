// Memory's service program (abox-hindsight.service, root in the extension's sandbox with Docker's socket):
//
//   compose.ts up      docker compose up -d --remove-orphans
//   compose.ts stop    the API's container stopped (the database stays up, for a restore)
//
// The unit gives Compose's project, file and images, the ports, Memory's model (HINDSIGHT_LLM_*) and, in
// $CREDENTIALS_DIRECTORY, the database password and the provider's key. The secrets go only into Compose's
// environment, for its interpolation: never an argument, a file or a line of output.
import { spawn, spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { type Env, Failure, api, fail } from "./pg.ts";

export const apis = ["openai", "anthropic", "gemini"];
// Hindsight's own ids for the OpenAI-compatible providers it knows (engine/providers/openai_compatible_llm.py,
// valid_providers): an openai-class model at one of them is Hindsight's provider of that id, so its own rules apply (one
// takes no strict json_schema, which every reflect turn asks for). llamacpp is left out: its image lacks llama.cpp.
export const openAICompatible = ["groq", "ollama", "ollama-cloud", "lmstudio", "minimax", "deepseek", "volcano", "openrouter",
  "requesty", "zai", "opencode-go", "atlas", "fireworks", "meta"];
export const dbCredential = "hindsight_db_password";
// the names the Compose file reads that are set only when they have a value, so a stale one never reaches it
const optional = ["HINDSIGHT_API_LLM_BASE_URL", "HINDSIGHT_API_LLM_REASONING_EFFORT"];
const secretNames = ["HINDSIGHT_DB_PASSWORD", "HINDSIGHT_API_LLM_API_KEY", "HINDSIGHT_API_DATABASE_URL"];

export interface Plan {
  args: string[];
  env: Env;
}

// plan: the docker command of an action and its whole environment (for up, the secrets too). Throws a Failure on
// anything missing or not as the unit gives it. A stop takes the API's container only.
export function plan(action: string | undefined, env: Env, read: (name: string) => string): Plan {
  if (action === "stop") {
    return { args: ["stop", "--time", "75", api], env: { ...env } };
  }
  if (action !== "up") {
    fail("usage: compose.ts up|stop");
  }
  const need = (name: string): string => {
    const v = env[name] ?? "";
    if (v === "") {
      fail(`${name} is not set (the unit sets it)`);
    }
    return v;
  };
  const port = (name: string): string => {
    const v = need(name);
    if (!/^[1-9][0-9]{0,4}$/.test(v) || Number(v) > 65535) {
      fail(`${name} is "${v}", not a port`);
    }
    return v;
  };
  const ui = port("HINDSIGHT_UI_PORT");
  const apiPort = port("HINDSIGHT_API_PORT");
  if (ui === apiPort) {
    fail(`HINDSIGHT_API_PORT is ${apiPort}, the UI's port too: give Memory's ports.api and ports.ui two ports`);
  }
  const llm = env.HINDSIGHT_LLM_API ?? "";
  if (!apis.includes(llm)) {
    fail(`HINDSIGHT_LLM_API is "${llm}": Memory's model has an openai, anthropic or gemini API`);
  }
  const credential = need("HINDSIGHT_LLM_CREDENTIAL");
  if (!/^provider_[a-z0-9][a-z0-9.-]*$/.test(credential)) {
    fail(`HINDSIGHT_LLM_CREDENTIAL is "${credential}", not a provider's key`);
  }

  const out: Env = { ...env };
  for (const name of [...optional, ...secretNames]) {
    delete out[name];
  }
  Object.assign(out, {
    HINDSIGHT_UI_PORT: ui,
    HINDSIGHT_API_PORT: apiPort,
    HINDSIGHT_API_LLM_PROVIDER: hindsightProvider(llm, env.HINDSIGHT_LLM_PROVIDER ?? ""),
    HINDSIGHT_API_LLM_MODEL: need("HINDSIGHT_LLM_MODEL"),
  });
  // the base URL and the reasoning are the OpenAI class's; never left to the provider's own default reasoning
  if (llm === "openai") {
    if (env.HINDSIGHT_LLM_BASE_URL) {
      out.HINDSIGHT_API_LLM_BASE_URL = env.HINDSIGHT_LLM_BASE_URL;
    }
    out.HINDSIGHT_API_LLM_REASONING_EFFORT = env.HINDSIGHT_LLM_REASONING || "none";
  }

  const password = read(dbCredential);
  out.HINDSIGHT_DB_PASSWORD = password;
  out.HINDSIGHT_API_LLM_API_KEY = read(credential);
  out.HINDSIGHT_API_DATABASE_URL = `postgresql://hindsight:${encodeURIComponent(password)}@db:5432/hindsight`;
  return { args: ["compose", "up", "-d", "--remove-orphans"], env: out };
}

// hindsightProvider: HINDSIGHT_API_LLM_PROVIDER for a model of API class api at provider id: the id when the class is
// openai and Hindsight knows the id (openAICompatible), else the class.
export function hindsightProvider(api: string, id: string): string {
  return api === "openai" && openAICompatible.includes(id) ? id : api;
}

// credentialReader: a credential's text from the unit's credentials folder, its last line end dropped.
export function credentialReader(env: Env): (name: string) => string {
  return (name) => {
    const folder = env.CREDENTIALS_DIRECTORY ?? "";
    if (folder === "") {
      fail("CREDENTIALS_DIRECTORY is not set (run from abox-hindsight.service)");
    }
    let text: string;
    try {
      text = readFileSync(join(folder, name), "utf8").replace(/\r?\n$/, "");
    } catch {
      fail(`the unit has no credential ${name}`);
    }
    if (text === "") {
      fail(`the credential ${name} is empty`);
    }
    return text;
  };
}

function run(action: string | undefined): void {
  let p: Plan;
  try {
    p = plan(action, process.env, credentialReader(process.env));
  } catch (e) {
    if (!(e instanceof Failure)) {
      throw e;
    }
    console.error(`hindsight: ${e.message}`);
    return process.exit(1);
  }
  const child = spawn("docker", p.args, { env: p.env, stdio: "inherit" });
  // the service's first process: a stop's signal goes to it, and to Compose through it
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => child.kill(signal));
  }
  child.on("error", (e) => {
    console.error(`hindsight: docker did not run: ${e.message}`);
    process.exit(1);
  });
  child.on("exit", (code) => {
    // after the removal took the project down there is nothing to stop
    if (code !== 0 && action === "stop" &&
      spawnSync("docker", ["container", "inspect", api], { env: p.env, stdio: "ignore" }).status !== 0) {
      console.log(`hindsight: ${api} is not there: nothing to stop`);
      return process.exit(0);
    }
    process.exit(code ?? 1);
  });
}

if (import.meta.main) {
  run(process.argv[2]);
}
