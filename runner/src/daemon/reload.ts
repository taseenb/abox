/**
 * agentd's reload (SIGHUP), at the start of the next tick: config, capacity, provider env and sockets read again.
 * - limits apply from that tick;
 * - an added repository starts from its first poll; a removed one with runs in flight stays, disabled, until they end;
 * - the models are checked again (new runs wait while the server does not answer), or, while the default harness's
 *   service is idle, at its first use (`modelsBeforeWork`: it starts on use); a run in flight keeps its models;
 * - providers serve from the next request; with no repo host agentd waits.
 * A file that does not parse keeps every value in force. status.json's `reload` says when and the digest read.
 */
import type { CapacityInfo } from "../capacity.js";
import type { AgentdConfig } from "../config.js";
import { readReload } from "../reloadinputs.js";
import { addScrubbedEnv, redact, sanitizeProcessEnv } from "../util.js";
import { admit } from "./admit.js";
import { boundWarnings, waitingFor } from "./bound.js";
import { secrets } from "./context.js";
import type { Deps } from "./deps.js";
import { retireProjectFolders } from "./recovery-slots.js";
import { harnessModels, harnessOfRun } from "./harnesses.js";
import { dequeue } from "./mentions.js";
import { checkModelsAgain } from "./modelsowed.js";
import { takeBackQueued } from "./queue.js";
import { refOfKey } from "./threads.js";
import { followRenames } from "./renames.js";
import { readHealth } from "./health.js";
import { writeBoxStatus, writePausedStatus } from "./status.js";

/** The start of status.json's `reload.error`. */
export const RELOAD_REFUSED = "reload refused";

export async function reload(d: Deps): Promise<void> {
  const reloader = d.reloader;
  if (!reloader) return;
  const at = new Date(d.now()).toISOString();
  const read = readReload(reloader.paths);
  if ("error" in read) {
    const error = redact(read.error, secrets(d));
    d.reload.last = { at, digest: read.digest, error: `${RELOAD_REFUSED}: ${error}` };
    d.log({ level: "error", msg: "reload refused: the values in force stay", error, digest: read.digest });
    writeStatusNow(d);
    return;
  }
  const { values } = read;
  const before = enabledSlugs(d.config);
  keepRunModels(d);
  const next = withDraining(d, values.config);
  const after = enabledSlugs(next);
  const added = after.filter((slug) => !before.includes(slug));
  const removed = before.filter((slug) => !after.includes(slug));
  // a project gone (not draining: no run of it is left) has its slots released, as at the next start
  const gone = d.config.projects.filter((project) => !next.projects.some((kept) => kept.name === project.name)).map((project) => project.name);
  // a repository added starts from its first poll: the source kept only the configured ones' positions at the last
  // acknowledgement (discover.ts), so one configured before starts from now too
  d.config = next;
  // a thread of a renamed project names it anew (renames.ts)
  followRenames(d);
  await dropUnlisted(d);
  await retireProjectFolders(d, gone);
  swapCapacity(d, values.capacity);
  addScrubbedEnv([...values.config.providerEnv, ...values.providerEnv]);
  sanitizeProcessEnv();
  const waited = waitingFor(d);
  // the providers found from now on: their sockets are read at each request, a repo host gone is waited for (bound.ts)
  reloader.hold(values.providers);
  d.reload.last = { at, digest: read.digest };
  d.log({
    level: "info",
    msg: "reloaded",
    digest: read.digest,
    slots: d.store.slots,
    ...(added.length > 0 ? { repos_added: added } : {}),
    ...(removed.length > 0 ? { repos_removed: removed } : {}),
  });
  const bound = d.bound();
  if (waited !== null && bound.host !== null) d.log({ level: "info", msg: "a repo host is found: agentd stops waiting", provider: bound.host });
  for (const warning of boundWarnings(bound)) d.log({ level: "warn", msg: warning });
  await checkModelsAgain(d);
  // the source's marks and the hosts' state, as they say them now
  await readHealth(d);
  writeStatusNow(d);
}

/** What a person asked for and has not begun goes when the new people list refuses them: queued starts and plain messages that wait. */
async function dropUnlisted(d: Deps): Promise<void> {
  // one with no account kept was admitted by its login when it was read: only a login off the list drops it
  const refused = (source: string, id: string, repo: string, account?: string): boolean => {
    const verdict = admit(d.config, { source, repo, person: { id, name: id, ...(account !== undefined ? { account } : {}) } });
    return verdict === "unlisted" || (verdict === "other-account" && account !== undefined);
  };
  let dropped = 0;
  for (const entry of d.state.data.mentions.pending.filter((one) => refused(one.item_source ?? one.source, one.by ?? one.author, one.repo, one.account))) {
    dequeue(d, (one) => one === entry);
    await takeBackQueued(d, entry, "release");
    dropped += 1;
  }
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    const kept = (record.inbox ?? []).filter((message) => !refused(refOfKey(key).source, message.by, record.repo ?? "", message.account));
    dropped += (record.inbox?.length ?? 0) - kept.length;
    if (kept.length > 0) record.inbox = kept;
    else delete record.inbox;
  }
  if (dropped === 0) return;
  d.state.save();
  d.log({ level: "info", msg: "dropped the waiting requests of people no longer on the people list", requests: dropped });
}

/** Each run in flight keeps the models it had (its harness's); the ended runs' go. */
function keepRunModels(d: Deps): void {
  const runs = d.store.list();
  const inFlight = new Set(runs.map((run) => run.run_id));
  for (const id of [...d.reload.runModels.keys()]) if (!inFlight.has(id)) d.reload.runModels.delete(id);
  for (const run of runs) {
    if (d.reload.runModels.has(run.run_id)) continue;
    const models = harnessModels(d, harnessOfRun(d, run));
    if (models) d.reload.runModels.set(run.run_id, models);
  }
}

/**
 * The config with what a run in flight still needs: a removed repository's entry (disabled, draining) while a run is on
 * it, a removed project's entry (draining: no new task starts in it) and its members' while a run of it is, and a
 * member's entry while a run holds it in its `members`.
 */
function withDraining(d: Deps, next: AgentdConfig): AgentdConfig {
  // slugs are one repository whatever their case (parseConfig refuses a duplicate so)
  const named = new Set(next.repos.map((repo) => repo.slug.toLowerCase()));
  const names = new Set(next.projects.map((project) => project.name));
  const projects = d.config.projects
    .filter((project) => !names.has(project.name) && d.store.list().some((run) => run.project === project.name))
    .map((project) => ({ ...project, draining: true as const }));
  const members = new Set(projects.flatMap((project) => project.repos.map((slug) => slug.toLowerCase())));
  for (const run of d.store.list()) for (const member of run.members ?? []) members.add(member.repo.toLowerCase());
  const kept = d.config.repos
    .filter((repo) => !named.has(repo.slug.toLowerCase()) && (d.store.inRepo(repo.slug).length > 0 || members.has(repo.slug.toLowerCase())))
    .map((repo) => ({ ...repo, enabled: false, draining: true as const }));
  if (kept.length === 0 && projects.length === 0) return next;
  return { ...next, repos: [...next.repos, ...kept], ...(projects.length > 0 ? { projects: [...next.projects, ...projects] } : {}) };
}

function enabledSlugs(config: AgentdConfig): string[] {
  return config.repos.filter((repo) => repo.enabled).map((repo) => repo.slug);
}

function swapCapacity(d: Deps, info: CapacityInfo): void {
  d.capacity.info = info;
  d.store.slots = info.slots;
  // as at the start: the live headroom is checked only where the capacity is known
  d.capacity.headroom = info.problem ? null : (d.capacity.headroom ?? d.reloader?.headroom() ?? null);
}

function writeStatusNow(d: Deps): void {
  if (d.isPaused()) writePausedStatus(d);
  else writeBoxStatus(d);
}
