import { readFileSync } from "node:fs";

import type { BoxIdentity } from "../observe/types.js";

/**
 * The first 8 hex of the manifest's `install_id` name the session cookie. Without a manifest or id (a box mid-install,
 * a test) the box has none.
 */
export function boxIdentity(instancePath: string, host: string): BoxIdentity {
  let id: string | null = null;
  try {
    const raw = (JSON.parse(readFileSync(instancePath, "utf8")) as { install_id?: unknown }).install_id;
    const head = typeof raw === "string" ? /^[0-9a-f]{8}/i.exec(raw)?.[0] : undefined;
    id = head === undefined ? null : head.toLowerCase();
  } catch {
    // no manifest, or not JSON
  }
  return { hostname: host.slice(0, 253), install_id: id };
}
