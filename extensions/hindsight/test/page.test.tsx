import { readFileSync } from "node:fs";
import { join } from "node:path";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { installStub } from "../../../web/kit/stub.js";

/** The hindsight extension's page (Memory), run as its frame runs it on the page kit's stub (web/kit/stub.js): it asks
 * abox's reads only, as its manifest declares, and shows Memory's service, model, banks and backup. */

const DIR = join(import.meta.dirname, "..", "..", "..", "extensions", "hindsight");
const read = (name: string) => readFileSync(join(DIR, "web", name), "utf8");
const BODY = /<body>([\s\S]*)<\/body>/.exec(read("index.html"))?.[1] ?? "";
const SCRIPT = read("app.js");
const MANIFEST = JSON.parse(readFileSync(join(DIR, "extension.json"), "utf8")) as { web?: { ops?: string[] } };

const ANSWERS: Record<string, unknown> = {
  "ext.status": {
    ok: true,
    extensions: [
      {
        id: "hindsight",
        installed: true,
        version: "2.3.0",
        status: "installed",
        units: [{ name: "abox-hindsight.service", state: "active" }],
        health: { check: "http://127.0.0.1:8888", ok: true },
        provides: [{ contract: "memory@1", url: "http://127.0.0.1:8888" }],
        ok: true,
      },
    ],
  },
  "ext.list": {
    file: "/home/admin/.abox/config.json",
    extensions: [
      { id: "docker", name: "Docker", options: {} },
      { id: "hindsight", name: "Memory", options: { ports: { type: "object", properties: { ui: { type: "number", default: 9999 } } } }, config: { ports: { ui: 9998 } } },
    ],
  },
  "model.show": {
    has_default: true,
    has_small: true,
    models: [
      { kind: "default", ref: "zai/glm-5", key_sealed: true },
      { kind: "small", ref: "deepseek/deepseek-chat#fast", key_sealed: false },
    ],
  },
  "provider.list": {
    providers: [
      { id: "zai", credential: "provider_zai", sealed: true, users: ["default model"], env_names: ["ZAI_API_KEY"] },
      { id: "deepseek", credential: "provider_deepseek", sealed: false, users: ["small model", "Memory"], env_names: ["DEEPSEEK_API_KEY"] },
    ],
  },
  "repos.list": {
    file: "/home/admin/.abox/config.json",
    repos: [
      { slug: "acme/api", entry: { slug: "acme/api", enabled: true }, deployed: true, values: 0 },
      { slug: "acme/old", entry: { slug: "acme/old", enabled: false }, deployed: true, values: 0 },
    ],
  },
  "backup.status": {
    scheduled: true,
    dir: "/var/backups/abox",
    last: { name: "abox-box-20261203-030000.tar.gz", at: "2026-12-03T03:00:00Z", age_h: 5, bytes: 1024, parts: ["abox/admin", "ext/hindsight"] },
  },
};

class KitError extends Error {
  kind: string;
  constructor(kind: string, message: string) {
    super(message);
    this.name = "AboxError";
    this.kind = kind;
  }
}

function page(answers: Record<string, unknown> = ANSWERS) {
  const calls = installStub(window, answers);
  document.body.innerHTML = BODY;
  (0, eval)(SCRIPT);
  return calls;
}

const rowOf = (list: string, title: string) => within(screen.getByRole("list", { name: list })).getByText(title).closest("li") as HTMLElement;

afterEach(() => {
  delete (window as { abox?: unknown }).abox;
  document.body.innerHTML = "";
});

describe("the hindsight extension's page", () => {
  it("declares abox's reads only, and asks nothing else", async () => {
    const ops = MANIFEST.web?.ops ?? [];
    expect(ops).toEqual(["ext.status", "ext.list", "model.show", "provider.list", "repos.list", "backup.status"]);
    for (const name of SCRIPT.match(/ask\("[a-z]+\.[a-z_]+"/g) ?? []) expect(ops).toContain(name.slice(5, -1));
    const calls = page();
    await screen.findByText("abox-hindsight.service");
    expect(calls.map((c) => c.name).sort()).toEqual([...ops].sort());
    expect(calls.find((c) => c.name === "ext.status")?.args).toEqual({ id: "hindsight" });
  });

  it("shows the service, the model and its key, the banks and the backup", async () => {
    page();
    await waitFor(() => expect(rowOf("Memory's service", "abox-hindsight.service").textContent).toContain("active"));
    expect(rowOf("Memory's service", "API").textContent).toContain("answers");
    expect(rowOf("Memory's service", "Web UI").textContent).toContain("ssh -N -L 9998:127.0.0.1:9998 ADMIN@BOX");
    expect(screen.getByText("Memory 2.3.0. sudo abox doctor checks its images and its database too.")).toBeInTheDocument();

    // the small model's provider names Memory: its base model, its key missing and how to seal it
    const model = screen.getByLabelText("Memory's model");
    expect(within(model).getByText("deepseek/deepseek-chat")).toBeInTheDocument();
    expect(model.textContent).toContain("the small model");
    expect(within(model).getByText("missing")).toBeInTheDocument();
    expect(within(model).getByText("sudo abox provider login deepseek")).toBeInTheDocument();

    expect(rowOf("Memory's banks", "acme/api").textContent).toContain("opted in");
    expect(rowOf("Memory's banks", "acme/old").textContent).toContain("disabled");

    const backup = screen.getByLabelText("Memory's backup");
    expect(within(backup).getByText("on")).toBeInTheDocument();
    expect(within(backup).getByText("abox-box-20261203-030000.tar.gz")).toBeInTheDocument();
    expect(within(backup).getByText("in it")).toBeInTheDocument();
  });

  it("says, section by section, what it could not ask", async () => {
    page({ ...ANSWERS, "backup.status": new KitError("unreachable", "the helper is down"), "repos.list": { repos: [] } });
    expect(await screen.findByText("Could not ask the box: the helper is down")).toBeInTheDocument();
    expect(screen.getByText(/No repository yet/)).toBeInTheDocument();
    expect(await screen.findByText("abox-hindsight.service")).toBeInTheDocument();
  });
});
