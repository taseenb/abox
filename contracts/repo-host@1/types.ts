// repo-host@1's types (README.md has each operation); a failure is a HostError (contracts/lib/host-error.ts). The box's
// Node runs this file with type stripping: no enum, no namespace, no parameter property, `import type` for a type.
import type { ContextComment, Health, OperationTable } from "../trigger@1/types.ts";

export { HostError, isHostError } from "../lib/host-error.ts";
export type { HostErrorBody, HostErrorKind } from "../lib/host-error.ts";

export interface CommitAuthor {
  name: string;
  email: string;
}

/** What the host calls a change, in its own words (GitHub: `pull request`, `pull requests`, `PR`). */
export interface ChangeWords {
  change: string;
  changes: string;
  /** The short form, where a text has little room (absent: `change`). */
  short?: string;
}

/**
 * `health`, from what the host knows already (no call to the code host). `auth` matches `^[a-z][a-z0-9-]{0,31}$`: the
 * mode the core shows (the host view's, revision 2: the only place it reads it); `unavailable` maps a repository to its reason; `protected` adds globs (at most 32, run/policy.ts' dialect) to the
 * core's CI/ownership paths. A word is 1-32 printable characters, no Markdown metacharacter, else agentd drops it.
 */
export interface HostHealth extends Health {
  auth: string;
  login: string;
  author: CommitAuthor;
  unavailable: Record<string, string>;
  words?: ChangeWords;
  protected?: string[];
}

export interface RepoSummary {
  slug: string;
  default_branch: string;
  can_push: boolean;
  private: boolean;
}

export interface RepoList {
  repos: RepoSummary[];
  /** The listing stopped at its page limit: there are more (GitHub: past 500 repositories, or 500 installations). */
  truncated?: boolean;
  /** What it could not list, in words (GitHub's App: an installation whose repositories it could not list). */
  notes?: string[];
}

export interface RepoState {
  slug: string;
  exists: boolean;
  default_branch: string | null;
  can_push: boolean;
  /** Present when it exists (absent only when the code host's answer did not say). */
  private?: boolean;
}

/** One question of `access`: `ok`, or not and `why` (one sentence that names the fix); `ok` with `why` "not checked" when the host could not tell. */
export interface AccessVerdict {
  ok: boolean;
  why?: string;
}

/**
 * The credential's kind, one lowercase word (`^[a-z][a-z0-9-]{0,31}$`, as `health`'s `auth`). GitHub's: `app`, its App's
 * installation tokens; `classic` or `fine-grained`, a personal access token. The core never switches on it: its words
 * are `credential`'s.
 */
export type AccessKind = "app" | "classic" | "fine-grained" | (string & {});

/**
 * `access`' answer: whether the box can push to the repository, (asked with `change=1`) whether it can open a change
 * there, and (asked with `paths`) whether it can push a change to those files; who the credential acts as, its kind and
 * its name. No credential, and no side effect on the repository.
 */
export interface RepoAccess {
  push: AccessVerdict;
  /** There only when asked (`change=1`). */
  change?: AccessVerdict;
  /**
   * Revision 3: whether the credential can push a change to the files asked (`paths`); there only when asked, and a
   * provider built for an older revision never has it. Not ok, with `push`'s `why`, when `push` is not.
   */
  paths?: AccessVerdict;
  login: string;
  kind: AccessKind;
  /**
   * Revision 2: the credential as a sentence's subject, in the provider's words (an App's: "The box's ... App"; a
   * token's: "The box's token"), 1-64 characters on one line. The core's refusals start with it ("The box's token cannot
   * push to acme/web."); a provider built for revision 1 has none, and the core says "The box's credential".
   */
  credential: string;
}

export type RootEntryType = "file" | "dir" | "symlink" | "submodule";

/**
 * `files`' answer (the repository wizard's inspect): `empty` when the repository has no commit yet (no root then), the
 * root's entries, and the text of each name asked that is a root file of UTF-8 text, at most `FILE_TEXT_MAX` bytes (a
 * name missing, larger or not text is left out).
 */
export interface RepoFiles {
  empty: boolean;
  root: Array<{ name: string; type: RootEntryType }>;
  files: Array<{ name: string; text: string }>;
}

/** The most `paths` one `access` takes, and the most characters of each (revision 3): past either it is refused. */
export const ACCESS_PATHS_MAX = 50;
export const ACCESS_PATH_CHARS = 1024;

/** The largest text `files` answers, in bytes (the core's `box.DetectFileMax`). */
export const FILE_TEXT_MAX = 262_144;

/** What a row of `checks` is about (revision 2): the credential itself, or the box's access to a repository. */
export type CheckSubject = "credential" | "access";

/**
 * One row of `checks`, which the core prints as given (the doctor, `abox auth test`). Revision 2: a row about the
 * credential or a repository's access says so in `about`, and an access row names its repository in `repo`; the host
 * view shows those rows alone, by these fields (never by the row's name). A row about neither has no `about`; one
 * about every repository (say, "not checked: the doctor's time ran out") has `about` `access` and no `repo`.
 */
export interface HostCheck {
  name: string;
  level: "ok" | "warn" | "fail";
  text: string;
  about?: CheckSubject;
  /** The repository's slug, on an `access` row about one repository. */
  repo?: string;
}

export type CredentialUse = "fetch" | "push";

/** Short-lived: asked before each git network operation, given to git's helper as environment, kept nowhere. */
export interface Credential {
  username: string;
  password: string;
  /**
   * When the password stops working, ISO 8601 (GitHub: the App's installation token, an hour); null when it does not
   * expire (a personal access token). The core keeps the password out of its logs until then and an hour more (one
   * that does not expire: for as long as it runs).
   */
  expires_at: string | null;
}

export type ChangeState = "open" | "closed" | "merged";

/** A change (GitHub: a pull request); its id is opaque (GitHub: owner/name#N). */
export interface Change {
  id: string;
  url: string;
  state: ChangeState;
  head: string;
  /** Not a draft. The optional fields are there when the host's answer has them. */
  ready?: boolean;
  base?: string;
  merged_at?: string | null;
  /** Its head is in another repository (a fork's). */
  cross_repository?: boolean;
  /** Its number, when the host numbers its changes (GitHub: the pull request's): the texts' `#N`. */
  number?: number;
  /**
   * The thread it is the agent's change for, when the host can tell (GitHub: the issue its agent branch names). The core
   * also knows its own changes by the branch and the id it recorded.
   */
  thread?: string;
  /** When it last changed (ISO 8601): the core's mark for `changes`' `since`. */
  updated_at?: string;
}

export interface ChangesQuery {
  slug: string;
  state?: "open" | "all";
  /** A prefix of the head branch. */
  branch?: string;
  /** The head branch exactly. */
  head?: string;
  /**
   * Only the changes updated at or after it (ISO 8601): the core asks from the newest `updated_at` it reconciled, less
   * a margin. A host may answer more (one that cannot tell answers them all); never fewer.
   */
  since?: string;
}

export interface RepoHost {
  health(): Promise<HostHealth>;
  repos(): Promise<RepoList>;
  repo(query: { slug: string }): Promise<RepoState>;
  /**
   * Whether the box can push to the repository and, with `change` `1`, open a change there (no side effect). `paths`
   * (revision 3, repeated): the files a push would change, from the repository's root. A host without it answers 404:
   * the caller then reads `repo`'s `can_push`.
   */
  access(query: { slug: string; change?: string; paths?: string[] }): Promise<RepoAccess>;
  /** The repository's root, and the texts of the root files named (the query's `names`, repeated). */
  files(query: { slug: string; names?: string[] }): Promise<RepoFiles>;
  remote(query: { slug: string }): Promise<{ url: string }>;
  /**
   * `renew`: the credential given last for this repository and use was refused (git's authentication failed); the host
   * drops it and answers a fresh one, or the same one when it has none fresher (a personal access token), and the core
   * does not try again with that. The refused credential is never sent back.
   */
  credential(body: { slug: string; use: CredentialUse; renew?: boolean }): Promise<Credential>;
  changes(query: ChangesQuery): Promise<{ changes: Change[] }>;
  /** Opens a draft change from the pushed `head`; an open change of the same head is answered instead. */
  draft(body: { slug: string; head: string; base: string; title: string; body: string }): Promise<Change>;
  change(query: { id: string }): Promise<Change>;
  diff(query: { id: string }): Promise<{ diff: string }>;
  /** The review thread the item `before` (an inline comment) is in, its comments before it; `found` false: never seen. */
  feedback(query: { id: string; before: string }): Promise<{ found: boolean; comments: ContextComment[] }>;
  /**
   * The host's own fresh diagnosis of its credential and of the repositories named (it asks the code host): `repos` the
   * enabled ones, `managed` every configured one (each the query's name, repeated).
   */
  checks(query: { repos?: string[]; managed?: string[] }): Promise<{ checks: HostCheck[] }>;
  /**
   * Revision 4: the account that a person's handle names now, as `trigger@1`'s `person.account` gives it. A handle that
   * is no person's is refused (403). A host without it answers 404, and no person can be added by a handle of its own.
   */
  account(query: { handle: string }): Promise<{ account: string }>;
}

export const REPO_HOST_OPERATIONS = {
  health: { operation: "health", route: ["GET", "/health"] },
  repos: { operation: "repo", route: ["GET", "/repos"] },
  repo: { operation: "repo", route: ["GET", "/repo"] },
  files: { operation: "repo", route: ["GET", "/repo/files"] },
  access: { operation: "access", route: ["GET", "/repo/access"] },
  remote: { operation: "remote", route: ["GET", "/repo/remote"] },
  credential: { operation: "credential", route: ["POST", "/repo/credential"] },
  changes: { operation: "changes", route: ["GET", "/changes"] },
  draft: { operation: "draft", route: ["POST", "/changes"] },
  change: { operation: "change", route: ["GET", "/change"] },
  diff: { operation: "change", route: ["GET", "/change/diff"] },
  feedback: { operation: "feedback", route: ["GET", "/change/feedback"] },
  checks: { operation: "checks", route: ["GET", "/checks"] },
  account: { operation: "account", route: ["GET", "/account"] },
} as const satisfies OperationTable<RepoHost>;
