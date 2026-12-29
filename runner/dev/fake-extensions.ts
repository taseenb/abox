import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import type { OpExtension, OpExtensions } from "../src/observe/ops-ext.js";
import type { OpExtOption, OpExtStatus } from "../src/observe/ops-types.js";

/** The fixture's box: its two harnesses, GitHub and Docker installed; mise and Memory in the catalog, not added. */
const INSTALLED = new Set(["claude-code", "docker", "github", "opencode"]);

interface Manifest {
  name: string;
  description: string;
  version: string;
  icon?: string;
  requires?: string[];
  options?: Record<string, OpExtOption>;
}

/**
 * Development only: `ext.list` and `ext.status` as a box with the first-party catalog answers them, from the repository's
 * own manifests (`extensions/ID/extension.json`), each icon as the helper carries it (ext.IconURL: a PNG data URL).
 */
export function fakeExtensions(tree: string): { list: () => OpExtensions; status: () => OpExtStatus } {
  const dir = join(tree, "extensions");
  const ids = readdirSync(dir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => entry.name)
    .sort();
  const extensions = ids.map((id): OpExtension => {
    const m = JSON.parse(readFileSync(join(dir, id, "extension.json"), "utf8")) as Manifest;
    const on = INSTALLED.has(id);
    return {
      id,
      name: m.name,
      description: m.description,
      version: m.version,
      configured: on,
      origin: "abox",
      // the manifest's options, as the box lists them: adding Memory asks for its model first, as on a box
      options: m.options ?? {},
      ...(m.requires !== undefined ? { requires: m.requires } : {}),
      ...(on ? { installed: m.version, status: "installed", config: {} } : {}),
      ...(m.icon !== undefined ? { icon: `data:image/png;base64,${readFileSync(join(dir, id, m.icon)).toString("base64")}` } : {}),
    };
  });
  return {
    list: () => ({ file: "/home/admin/.abox/config.json", extensions }),
    status: () => ({
      extensions: extensions.map((x) => ({ id: x.id, installed: x.installed !== undefined, ...(x.installed !== undefined ? { version: x.installed, status: "installed" } : {}), ok: true })),
      ok: true,
    }),
  };
}
