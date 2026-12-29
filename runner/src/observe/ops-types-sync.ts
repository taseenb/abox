/**
 * Results of the admin helper's config sync operations (cli/internal/ops/configsync.go), split from `ops-types.ts`.
 * Dependency-free like `types.ts`: only types.
 */

/**
 * config.state: the deployed configuration set (config.json, prompts/…, the harness's folder) by path, each file's
 * sha256; synced: the last `abox config sync`'s record (null before the first); changed: the files that differ from it.
 */
export interface OpConfigSyncState {
  digest: string;
  files: Record<string, string>;
  synced: Record<string, string> | null;
  changed: string[];
}
