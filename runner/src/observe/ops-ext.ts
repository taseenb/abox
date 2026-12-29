/**
 * An extension's entry in `ext.list` (cli/internal/ops/exts.go's ExtEntry), split from `ops-types.ts`, with its ops for
 * the web's generated form (`ExtEntryOp`, the shape of `abox ext ops ID --json`). Types only.
 */
import type { OpExtOption, OpExtSource, OpRisk } from "./ops-types.js";

/** `ext.list`: the catalog's extensions and the admin's file they are configured in. */
export interface OpExtensions {
  file: string;
  extensions: OpExtension[];
}

export interface OpExtension {
  id: string;
  name: string;
  description: string;
  version: string;
  requires?: string[];
  installed?: string;
  status?: string;
  configured: boolean | null;
  origin: "abox" | "outside";
  source?: OpExtSource;
  problem?: string;
  latest?: string;
  /** Its manifest has a data hook (data.backup or data.restore): ext.backup and ext.restore work on it. */
  data?: boolean;
  /** Its manifest's level (absent: a broken one whose manifest does not load). */
  risk?: OpRisk;
  /** The contracts its manifest provides, sorted (absent: none). */
  provides?: string[];
  options: Record<string, OpExtOption>;
  config?: Record<string, unknown>;
  /** Its icon, a 256 × 256 PNG as a data URL (`data:image/png;base64,…`); absent: none (the kind's icon instead). */
  icon?: string;
  /** An installed extension's ops a person may run (its callbacks left out); absent: none. */
  ops?: OpExtOp[];
}

/** An op's argument as its manifest declares it (`ext.OpArg`); a secret is sent only in the op's arguments, never shown. */
export interface OpExtOpArg {
  type: "string" | "number" | "boolean" | "secret";
  description: string;
  enum?: string[];
  /** A regular expression the value matches (the box checks it again). */
  pattern?: string;
  /** The value's longest length, in bytes. */
  max_len?: number;
}

/** One op an admin may ask (`POST /api/ops` with its name, ID.NAME). */
export interface OpExtOp {
  name: string;
  summary: string;
  /** It changes the box: the web asks to confirm it. */
  write: boolean;
  /** It needs a fresh login (the server answers `fresh-login` otherwise). */
  sensitive: boolean;
  /** It begins a browser hand-off: asked with `return_path`, it answers the flow `/handoff/new?flow=` continues. */
  handoff: boolean;
  args: Record<string, OpExtOpArg>;
}
