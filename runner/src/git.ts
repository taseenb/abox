/**
 * agentd's git, host-neutral: no hooks or file-system monitor; clone, fetch and push get the repo host's remote and a
 * credential asked before each, handed to a transient helper as environment.
 */
import { existsSync } from "node:fs";

import { HostError, type Credential, type CredentialUse, type RepoHost } from "./contracts.js";
import { RepoLocks } from "./gitlock.js";
import { runOnce, trustedPath, type SpawnResult } from "../../contracts/lib/run.js";
import { verifyEnv } from "./util.js";

interface CommitAuthor {
  name: string;
  email: string;
}

/** A local test remote (`localTestRemote`): each repository's URL, and the protocols git may use for it. */
export interface GitRemote {
  url(slug: string): string;
  protocols: readonly string[];
}

const LOCAL_TEST_REMOTE_REFUSED =
  "ABOX_AGENTD_GIT_REMOTE is a test setting for local repositories only (an absolute path, file:///… or http:// on 127.0.0.1, localhost or [::1]): agentd does not start with it set to anything else";

const LOOPBACK_HOSTS = new Set(["127.0.0.1", "localhost", "[::1]"]);

/**
 * Test setting ABOX_AGENTD_GIT_REMOTE (`{owner}`, `{name}`): an absolute path, file:///, or http:// on the loopback
 * only; anything else is refused, so agentd never falls back to the repo host's remote.
 */
export function localTestRemote(template: string): GitRemote {
  const refused = new Error(LOCAL_TEST_REMOTE_REFUSED);
  if (/[\u0000-\u001f\u007f]/.test(template)) throw refused;
  const url = (slug: string): string => {
    const [owner = "", name = ""] = slug.split("/");
    return template.replaceAll("{owner}", owner).replaceAll("{name}", name);
  };
  if (template.startsWith("/") || template.startsWith("file:///")) return { url, protocols: ["file"] };
  const http = /^http:\/\/([^/]*)/i.exec(template);
  if (http && !http[1]?.includes("{")) {
    let parsed: URL;
    try {
      parsed = new URL(url("o/r"));
    } catch {
      throw refused;
    }
    if (parsed.username === "" && parsed.password === "" && LOOPBACK_HOSTS.has(parsed.hostname.toLowerCase())) {
      return { url, protocols: ["http"] };
    }
  }
  throw refused;
}

/**
 * The protocol git may use for a remote: `https` (host, no user or password); with `local` (tests only) also `file`
 * and loopback `http`. Null for anything else.
 */
export function remoteProtocol(url: string, local = false): "https" | "file" | "http" | null {
  if (/[\u0000-\u0020\u007f]/.test(url)) return null;
  if (local && (url.startsWith("/") || url.startsWith("file:///"))) return "file";
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return null;
  }
  if (parsed.username !== "" || parsed.password !== "") return null;
  if (parsed.protocol === "https:" && parsed.hostname !== "") return "https";
  return local && parsed.protocol === "http:" && LOOPBACK_HOSTS.has(parsed.hostname.toLowerCase()) ? "http" : null;
}

export type GitHost = Pick<RepoHost, "remote" | "credential">;

export interface GitOptions {
  /** Asked before each clone, fetch and push: the repository's remote (cached) and a credential (never kept). */
  host: GitHost;
  author: CommitAuthor;
  gitBin?: string;
  /** Tests only (ABOX_AGENTD_GIT_REMOTE, `localTestRemote`): a local repository, which wins over the host's remote. */
  testRemote?: GitRemote;
  home?: string | null;
  ca?: { file: string; dir: string };
}

const SYSTEM_CA = { file: "/etc/ssl/certs/ca-certificates.crt", dir: "/etc/ssl/certs" };

/** Every git command: no hook and no file-system monitor runs. */
export const LOCAL_ARGS = ["-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"];

/** The variables a network command's credential is in, for its helper only: never an argument, never another child's. */
const CREDENTIAL_ENV = { username: "ABOX_GIT_USERNAME", password: "ABOX_GIT_PASSWORD" } as const;

const CREDENTIAL_HELPER = '!f() { test "$1" = get || exit 0; echo "username=$ABOX_GIT_USERNAME"; echo "password=$ABOX_GIT_PASSWORD"; }; f';

/**
 * clone, fetch and push: the credential goes to the repository's own URL only (a URL an agent rewrote with
 * `url.*.insteadOf` gets nothing); every helper configured before is cleared first.
 */
export function networkArgs(url: string, protocols: readonly string[]): string[] {
  return [
    "-c",
    "protocol.allow=never",
    ...protocols.flatMap((protocol) => ["-c", `protocol.${protocol}.allow=always`]),
    "-c",
    "credential.helper=",
    "-c",
    "credential.useHttpPath=true",
    "-c",
    `credential.${url}.helper=${CREDENTIAL_HELPER}`,
    "-c",
    `http.${url}.sslVerify=true`,
  ];
}

/**
 * For a command that unpacks or compares what an agent wrote: git ends itself when one allocation is larger than this, so
 * a small object that unpacks to gigabytes cannot use up agentd's memory. No manual page of git names the variable; the tests hold it.
 */
export const UNTRUSTED_ENV = { GIT_ALLOC_LIMIT: "256m" } as const;

const GIT_AUTH_FAILED = /Authentication failed|Invalid username or (?:password|token)|returned error: 401\b/i;

/** The repo host's rate limit, in git's own lines or the host's (`remote:`). No name or URL can match: each phrase has a space. */
const GIT_RATE_LIMITED = /^(?:fatal|error|remote): .*(?:returned error: 429\b|\brate limit|too many requests|abuse detection)/im;

/**
 * git's children read no configuration an agent can write (no global or XDG file), find no program in the service's home, never prompt, never skip TLS verification, and hold no credential
 * but a network command's own.
 */
function gitEnv(base: NodeJS.ProcessEnv, home: string | null | undefined): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = {
    ...base,
    PATH: trustedPath(base.PATH, home),
    XDG_CONFIG_HOME: "/nonexistent",
    GIT_CONFIG_GLOBAL: "/dev/null",
    GIT_TERMINAL_PROMPT: "0",
  };
  delete env.GIT_SSL_NO_VERIFY;
  delete env[CREDENTIAL_ENV.username];
  delete env[CREDENTIAL_ENV.password];
  return env;
}

interface Shared {
  locks: RepoLocks;
  remotes: Map<string, { url: string; protocols: readonly string[] }>;
}

/** Only clone, fetch and push hold a credential: through the child's environment (never an argument), never written to the clone. */
export class Git {
  private readonly options: GitOptions;
  private readonly repo: string | null;
  private readonly shared: Shared;
  readonly author: CommitAuthor;
  private readonly gitBin: string;
  private readonly baseEnv: NodeJS.ProcessEnv;

  constructor(
    options: GitOptions,
    repo: string | null = null,
    shared: Shared = { locks: new RepoLocks(), remotes: new Map() },
  ) {
    this.options = options;
    this.repo = repo;
    this.shared = shared;
    this.author = options.author;
    this.gitBin = options.gitBin ?? "git";
    this.baseEnv = gitEnv(verifyEnv(process.env), options.home === undefined ? process.env.HOME : options.home);
  }

  get binary(): string {
    return this.gitBin;
  }

  environment(): NodeJS.ProcessEnv {
    return { ...this.baseEnv };
  }

  forRepo(slug: string): Git {
    return new Git(this.options, slug, this.shared);
  }

  withAuthor(author: CommitAuthor): Git {
    return new Git({ ...this.options, author }, this.repo, this.shared);
  }

  /** A local command: no credential. Past `maxBuffer` (32 MiB) the output is cut (`truncated`). `untrusted`: see UNTRUSTED_ENV. */
  async tryRun(
    args: string[],
    options: { cwd?: string; timeoutMs?: number; input?: string; maxBuffer?: number; untrusted?: boolean } = {},
  ): Promise<SpawnResult> {
    return this.shared.locks.run(this.repo, () => runOnce(this.gitBin, [...LOCAL_ARGS, ...args], {
      cwd: options.cwd,
      env: options.untrusted ? { ...this.baseEnv, ...UNTRUSTED_ENV } : this.baseEnv,
      input: options.input,
      timeoutMs: options.timeoutMs ?? 15 * 60_000,
      maxBuffer: options.maxBuffer ?? 32 * 1024 * 1024,
    }));
  }

  async run(
    args: string[],
    options: { cwd?: string; timeoutMs?: number; input?: string } = {},
  ): Promise<string> {
    const result = await this.tryRun(args, options);
    if (result.code !== 0) {
      throw new Error(
        `git ${args.slice(0, 4).join(" ")} failed (exit ${result.code}): ${
          result.stderr.trim() || result.stdout.trim()
        }`,
      );
    }
    return result.stdout;
  }

  /** Whether a push credential can be had now: the repo host is asked one, which is not kept. */
  async credential(): Promise<void> {
    await this.ask(this.slug("push"), "push");
  }

  async remoteOf(slug: string): Promise<string> {
    return (await this.remoteFor(slug)).url;
  }

  async clone(slug: string, dir: string): Promise<void> {
    await this.network(slug, "fetch", (url) => ["clone", url, dir], { timeoutMs: 10 * 60_000 });
  }

  async fetch(dir: string): Promise<void> {
    await this.network(this.slug("fetch"), "fetch", (url) => ["fetch", "--prune", url, "+refs/heads/*:refs/remotes/origin/*", "+refs/tags/*:refs/tags/*"], {
      cwd: dir,
      timeoutMs: 10 * 60_000,
    });
  }

  async push(dir: string, branch: string): Promise<void> {
    await this.network(this.slug("push"), "push", (url) => ["push", url, `refs/heads/${branch}:refs/heads/${branch}`], {
      cwd: dir,
      timeoutMs: 15 * 60_000,
    });
    await this.run(["update-ref", `refs/remotes/origin/${branch}`, `refs/heads/${branch}`], { cwd: dir });
  }

  private slug(what: string): string {
    if (this.repo === null) throw new Error(`git ${what} needs a repository (Git.forRepo)`);
    return this.repo;
  }

  /** The repo host's https remote for `slug`, asked once; its link is where a public text may point (`publicText`). */
  async hostRemote(slug: string): Promise<string> {
    const cached = this.shared.remotes.get(slug);
    if (cached) return cached.url;
    const { url } = await this.options.host.remote({ slug });
    const protocol = typeof url === "string" ? remoteProtocol(url) : null;
    if (protocol === null) throw new Error(`the repo host's remote for ${slug} is not an https:// URL without a user or password`);
    this.shared.remotes.set(slug, { url, protocols: [protocol] });
    return url;
  }

  private async remoteFor(slug: string): Promise<{ url: string; protocols: readonly string[] }> {
    const test = this.options.testRemote;
    if (test) return { url: test.url(slug), protocols: test.protocols };
    const url = await this.hostRemote(slug);
    return this.shared.remotes.get(slug) ?? { url, protocols: ["https"] };
  }

  /** A credential the helper can echo: two strings with no control character (a newline would add a field). */
  private async ask(slug: string, use: CredentialUse, renew = false): Promise<Credential> {
    const answer = await this.options.host.credential({ slug, use, ...(renew ? { renew: true } : {}) });
    const { username, password } = answer ?? {};
    if (typeof username !== "string" || typeof password !== "string" || /[\u0000-\u001f\u007f]/.test(username + password)) {
      throw new Error(`the repo host's credential for ${slug} is not a username and a password of plain text`);
    }
    return answer;
  }

  /**
   * One network command. A first authentication failure asks the host once more with `renew`: a fresh credential is
   * tried once; the same one again is not. The host's rate limit is a `rate` HostError.
   */
  private async network(
    slug: string,
    use: CredentialUse,
    command: (url: string) => string[],
    options: { cwd?: string; timeoutMs: number },
  ): Promise<string> {
    const { url, protocols } = await this.remoteFor(slug);
    const args = command(url);
    const ca = this.options.ca ?? SYSTEM_CA;
    const tls: NodeJS.ProcessEnv = existsSync(ca.file) ? { GIT_SSL_CAINFO: ca.file, GIT_SSL_CAPATH: ca.dir } : {};
    let given = await this.ask(slug, use);
    for (let attempt = 0; ; attempt += 1) {
      const env = { ...this.baseEnv, ...tls, [CREDENTIAL_ENV.username]: given.username, [CREDENTIAL_ENV.password]: given.password };
      const result = await this.shared.locks.run(slug, () => runOnce(this.gitBin, [...LOCAL_ARGS, ...networkArgs(url, protocols), ...args], {
        cwd: options.cwd,
        env,
        timeoutMs: options.timeoutMs,
        maxBuffer: 32 * 1024 * 1024,
      }));
      if (result.code === 0) return result.stdout;
      const detail = result.stderr.trim() || result.stdout.trim();
      if (attempt === 0 && GIT_AUTH_FAILED.test(detail)) {
        const fresh = await this.ask(slug, use, true);
        if (fresh.username !== given.username || fresh.password !== given.password) {
          given = fresh;
          continue;
        }
      }
      const failure = new Error(`git ${args.slice(0, 4).join(" ")} failed (exit ${result.code}): ${detail}`);
      throw GIT_RATE_LIMITED.test(detail) ? new HostError("rate", failure.message, { cause: failure }) : failure;
    }
  }
}
