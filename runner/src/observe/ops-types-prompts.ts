/**
 * Results of the admin helper's prompt operations (cli/internal/ops/prompts.go), split from `ops-types.ts`.
 * Dependency-free like `types.ts`: only types.
 */

export type OpPromptState = "default" | "yours" | "yours, default changed" | "yours, base unknown";

export interface OpPromptItem {
  name: string;
  kind: "run" | "agent";
  description: string;
  state: OpPromptState;
  applied: boolean;
}

export interface OpPrompts {
  source: string;
  deployed: string;
  prompts: OpPromptItem[];
  problems: string[];
  warnings: string[];
}

export interface OpPromptPlaceholder {
  name: string;
  required: boolean;
}

/**
 * `front_matter` is abox's, which an agent's body sits under; the override's digest is `prompts.write`'s `base` (""
 * without one).
 */
export interface OpPromptText {
  name: string;
  kind: "run" | "agent";
  description: string;
  state: OpPromptState;
  yours?: string;
  base?: string;
  default: string;
  digest: string;
  placeholders: OpPromptPlaceholder[];
  front_matter?: string;
  changed?: string[];
}

export interface OpPromptBackup {
  stamp: string;
  bytes: number;
  base: boolean;
}

export interface OpPromptBackups {
  name: string;
  dir: string;
  backups: OpPromptBackup[];
}
