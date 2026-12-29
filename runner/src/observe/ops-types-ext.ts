/**
 * Results of the admin helper's extension operations (cli/internal/ops/ext*.go), split from `ops-types.ts`. Types only:
 * the consent is `ops-types.ts`'s.
 */
import type { OpConsent } from "./ops-types.js";

export interface OpExtUpdatePlan {
  consent?: OpConsent;
  digest: string;
  pinned?: string;
  newest?: string;
}

export interface OpExtStagePlan {
  consent?: OpConsent;
  digest: string;
}

export interface OpExtChanged {
  id: string;
  action: string;
  also?: string[];
  applied: boolean;
  deleted?: string[];
  targets?: string[];
}

/** ext.backup: the archive written under /var/backups/abox/ID ("" when there was nothing to back up). */
export interface OpExtBackedUp {
  id: string;
  archive: string;
}

/** ext.restore: without archive, the extension's archives in /var/backups/abox/ID, newest first; with one, restored, and before:
 * the archive of the data that it replaced (absent when there was none). */
export interface OpExtRestored {
  id: string;
  archives: string[];
  restored?: string;
  before?: string;
}
