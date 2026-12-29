// The session policy: what the person's Claude Code TUI reads as its managed settings. A session's
// unit binds the config folder's session/ read-only onto /etc/claude-code (Claude Code's own managed path); the agents'
// runs keep the SDK's managedSettings (managed-settings.json beside it). It is the box's policy with Claude Code asking
// as on a local machine: defaultMode "default", and only reading and searching allowed without asking. The denials,
// the hooks' lock, the bypass's lock and env are the box's, with one variable more (SESSION_ENV) (git is not denied there, so it stays allowed).
// allowManagedPermissionRulesOnly keeps every allow rule to this file's: a repository's .claude/settings.json
// cannot allow Bash, Edit or Write. The person's own "always allow" answers do not stick either.
// The session text: session/CLAUDE.md, the core's config/session/AGENTS.md byte for byte, which the same
// bind makes /etc/claude-code/CLAUDE.md, Claude Code's managed instructions. The agents' runs never read it.

// SESSION_POLICY_FILE: the session policy's path in the config folder (box.DevSessionConfigDir).
export const SESSION_POLICY_FILE = "session/managed-settings.json";

// SESSION_TEXT: the session text's path in the config folder (the core's config/session/AGENTS.md).
export const SESSION_TEXT = "session/CLAUDE.md";

// SESSION_ENV: the script a session's shell commands run first (config/session-env.sh): a repository's environment. The
// policy names it by its path in the unit, so it is there only while the unit's bind is.
export const SESSION_ENV = "session/abox-env.sh";
const SESSION_ENV_BOUND = "/etc/claude-code/abox-env.sh";

export interface SessionPaths {
  /** The person's folders (~/work), the repository env files' folder (/etc/abox/repo-env), the proxy's env file. */
  session_work: string;
  repo_env_dir: string;
  proxy_env_file: string;
}

const quote = (value: string): string => `'${value.split("'").join(`'\\''`)}'`;

// sessionEnv: the script with its paths filled in.
export function sessionEnv(template: string, p: SessionPaths): string {
  const text = template.replaceAll("__ABOX_SESSION_WORK__", () => quote(p.session_work))
    .replaceAll("__ABOX_REPO_ENV_DIR__", () => quote(p.repo_env_dir)).replaceAll("__ABOX_PROXY_ENV_FILE__", () => quote(p.proxy_env_file));
  if (text.includes("__ABOX_")) throw new Error(`${SESSION_ENV}: a placeholder was left unfilled`);
  return text;
}

// SESSION_DENIALS: what the person's session never reads or edits, beside the box's denials.
export const SESSION_DENIALS = ["Read(~/.git-credentials)", "Edit(~/.git-credentials)"];

// SESSION_ALLOW: the tools a local Claude Code runs without asking (reading and searching); never Edit, Write or Bash.
export const SESSION_ALLOW = ["Read", "Glob", "Grep", "LS", "TodoWrite", "Task", "Agent"];

type Obj = Record<string, unknown>;

// sessionPolicy: the box's policy (as rendered) with defaultMode "default", allow kept to SESSION_ALLOW's tools,
// SESSION_DENIALS after the box's denials, and only the managed tier's permission rules read.
export function sessionPolicy(policy: Obj): Obj {
  const doc = structuredClone(policy);
  doc.allowManagedPermissionRulesOnly = true;
  // Claude Code runs it before each Bash command, and a repository's settings cannot name another
  doc.env = { ...((doc.env ?? {}) as Obj), CLAUDE_ENV_FILE: SESSION_ENV_BOUND };
  const permissions = (doc.permissions ?? {}) as Obj;
  const allow = ((permissions.allow as string[] | undefined) ?? []).filter((t) => SESSION_ALLOW.includes(t));
  const deny = [...((permissions.deny as string[] | undefined) ?? []), ...SESSION_DENIALS];
  doc.permissions = { ...permissions, defaultMode: "default", allow, deny };
  return doc;
}
