/**
 * The daemon's outside world for its unit tests: the contracts' fakes (contracts/trigger@1/fake.ts,
 * contracts/repo-host@1/fake.ts) as its event source and repo host (a thread's status is the event source's
 * `statuses`; what its channel shows and whether it is open, its `threads`; every call, its `calls`). Give `ports()` to
 * `testExternal` as `sources` (the one source, `events`, by its name) and `host`.
 */
import { oneSlot } from "../src/capacity.js";
import type { TriggerSource } from "../src/contracts.js";
import type { Bound } from "../src/daemon/bound.js";
import type { External } from "../src/daemon/deps.js";
import { fakeEvents, type FakeEventsSeed, type FakeItem } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost, type FakeRepoHostSeed } from "../../contracts/repo-host@1/fake.ts";

export function ports(seed: { events?: FakeEventsSeed; host?: FakeRepoHostSeed } = {}) {
  const events = fakeEvents(seed.events);
  return { events, host: fakeRepoHost(seed.host), sources: sourcesOf(events) };
}

/** `Deps.sources` of the sources given, by their names. */
export function sourcesOf(...sources: Array<{ name: string }>): () => ReadonlyMap<string, TriggerSource> {
  return () => new Map(sources.map((source) => [source.name, source as unknown as TriggerSource]));
}

export type Ports = ReturnType<typeof ports>;

/** The commits' author in the core's tests: the core's own when the repo host names none (agentd.ts `hostAuthor`). */
export const TEST_AUTHOR = { name: "abox", email: "abox@localhost" } as const;

/** A `/abox` comment of alice's on `repo#number` as GitHub's source gives it: its id names the comment, its `ref` the same. */
export function item(repo: string, number: number, id: number, text = "", options: Partial<FakeItem> = {}): FakeItem {
  return {
    id: `${repo}#issue:${id}`,
    source: "fake",
    thread: `${repo}#${number}`,
    thread_short: `issue-${number}`,
    kind: "command",
    text,
    person: { id: "alice", name: "alice" },
    reply_to: `issue:${number}`,
    repo,
    at: "2026-11-16T12:00:00Z",
    ref: String(id),
    ...options,
  };
}

/**
 * A test's `External`: the fields it gives (its fakes, unchecked), and for the rest what agentd's tests take as none:
 * no source, the host named as the first source given (GitHub's one provider serves both) or `host`, no health, no
 * credentials or repository values, one slot, no restart owed, no reloader, no watchdog, a ledger that keeps nothing.
 */
export function testExternal(given: { [K in keyof External]?: unknown } = {}): External {
  const sources = (given.sources as External["sources"] | undefined) ?? (() => new Map<string, TriggerSource>());
  const bound = (): Bound => {
    const names = [...sources().keys()].sort();
    return { host: names[0] ?? "host", sources: names };
  };
  return {
    sources,
    bound,
    health: { sources: {}, host: null },
    harness: { instance: "1" },
    daemonSecrets: [],
    held: { current: () => [] },
    values: { env: () => ({}), plain: () => [] },
    capacity: oneSlot(),
    restartOwed: () => null,
    reloader: null,
    reloaded: null,
    exit: null,
    // no line kept: a rig that reads the ledger gives its own
    ledger: { appendEvent: () => {} },
    // a field given as undefined takes the default (a rig's optional parameter)
    ...Object.fromEntries(Object.entries(given).filter(([, value]) => value !== undefined)),
  } as unknown as External;
}
