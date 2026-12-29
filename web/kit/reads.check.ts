// Not part of the kit: a typecheck (runner/tsconfig.pages.json, `npm run typecheck` in runner/ and tests/fast.sh
// runner) that holds the kit's AboxReads (web/kit/abox.d.ts) identical to the web's own answer types. A field that
// differs, is added or is dropped on either side fails here: copy the change into abox.d.ts, `Op` named `Abox`.
import type { OpExtensions } from "../../runner/src/observe/ops-ext.ts";
import type { OpHarnessSignin, OpHarnessStatus } from "../../runner/src/observe/ops-types-harness.ts";
import type {
  OpAuthStatus,
  OpBackupStatus,
  OpConfigApplied,
  OpExtStatus,
  OpHostView,
  OpLoggedIn,
  OpModels,
  OpPieces,
  OpPieceText,
  OpPlanned,
  OpProviders,
  OpRepos,
} from "../../runner/src/observe/ops-types.ts";

/** The web's answer of each read (web/src/lib/config.ts, settings.ts, views/health-backup.tsx, health-harnesses.tsx). */
interface WebReads {
  "auth.status": OpAuthStatus;
  "backup.status": OpBackupStatus;
  "ext.list": OpExtensions;
  "ext.status": OpExtStatus;
  "harness.files_list": OpPieces;
  "harness.files_read": OpPieceText;
  "harness.signin": OpHarnessSignin;
  "harness.status": OpHarnessStatus;
  "model.show": OpModels;
  "provider.list": OpProviders;
  "repos.host": OpHostView;
  "repos.list": OpRepos;
}

/** true only when A and B are the same type: each field, its type and whether it is optional. */
type Same<A, B> = (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2 ? true : false;

export const sameReads: Same<keyof AboxReads, keyof WebReads> = true;
export const sameAnswers: { [K in keyof WebReads]: Same<AboxReads[K], WebReads[K]> } = {
  "auth.status": true,
  "backup.status": true,
  "ext.list": true,
  "ext.status": true,
  "harness.files_list": true,
  "harness.files_read": true,
  "harness.signin": true,
  "harness.status": true,
  "model.show": true,
  "provider.list": true,
  "repos.host": true,
  "repos.list": true,
};

/** The web's answer of each write a harness's page may ask for its own subscription provider (settings-providers.tsx). */
interface WebSubscriptionWrites {
  "provider.login": OpLoggedIn;
}

export const sameSubscriptionWrites: Same<keyof AboxSubscriptionWrites, keyof WebSubscriptionWrites> = true;
export const sameSubscriptionAnswers: { [K in keyof WebSubscriptionWrites]: Same<AboxSubscriptionWrites[K], WebSubscriptionWrites[K]> } = {
  "provider.login": true,
};

/** true when every value of A is a B: the kit's narrow view of a write's answer (B) holds for the web's own (A). */
type Within<A, B> = [A] extends [B] ? true : false;

// the harness's writes: the kit names the part of the web's answers a page reads
export const plannedWithin: Within<OpPlanned, AboxPlannedWrite> = true;
export const appliedWithin: Within<OpConfigApplied, AboxAppliedWrite> = true;
