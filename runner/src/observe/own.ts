import { existsSync, mkdirSync, rmSync } from "node:fs";
import { join } from "node:path";

import { atomicWrite } from "../shared.js";
import { SAFE_NAME } from "../util.js";

/**
 * The only place in `runner/src/web/` and `runner/src/observe/` that writes to the file system, and only inside
 * `ABOX_WEB_INDEX_DIR`; a test fails when a write call appears elsewhere. A name is a plain file name, never a path.
 */

export class OwnDir {
  readonly dir: string;

  constructor(dir: string) {
    this.dir = dir;
  }

  ensure(): void {
    mkdirSync(this.dir, { recursive: true, mode: 0o700 });
  }

  path(name: string): string {
    if (!SAFE_NAME.test(name)) throw new Error(`not a plain file name: ${JSON.stringify(name)}`);
    return join(this.dir, name);
  }

  exists(name: string): boolean {
    return existsSync(this.path(name));
  }

  /** Atomic (`atomicWrite`: a sibling, then a rename). Mode 0600. */
  writeAtomic(name: string, text: string): void {
    const target = this.path(name);
    this.ensure();
    atomicWrite(target, text);
  }

  remove(name: string): void {
    rmSync(this.path(name), { force: true });
  }
}
