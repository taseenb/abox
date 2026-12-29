/**
 * The providers agentd found, held until a reload. With no repo host agentd waits for repo-host@1: no discovery, no
 * new run; a reload that brings one resumes. With no event source it discovers nothing, and the rest runs.
 */
import { ADD_ONE, NO_HARNESS, agentdProviders, harnessSocket, providersDir, type AgentdProviders } from "../providers.js";

export interface Bound {
  /** The repo host's provider id; null: none is found (agentd waits for repo-host@1). */
  host: string | null;
  /** The event sources' provider ids, in id order (the order of a pass); empty: none is found (no discovery). */
  sources: string[];
  /** The repo hosts' ids when several have a socket: repo-host@1 allows one, so agentd binds none (as the CLI). */
  several?: string[];
}

/** The contract agentd waits for while it has no repo host. */
export const WAITS_FOR = "repo-host@1";

/** `repo-host@1` while no repo host is found, else null. */
export function waitingFor(d: { readonly bound: () => Bound }): string | null {
  return d.bound().host === null ? WAITS_FOR : null;
}

/** The event source whose provider is the repo host's: an unrecorded change is that source's thread. */
export function hostSource(bound: Bound): string | null {
  return bound.host !== null && bound.sources.includes(bound.host) ? bound.host : null;
}

/** What agentd says of the providers it found, one line each (logged at its start and at a reload; status.json's `warnings`). */
export function boundWarnings(bound: Bound): string[] {
  return [
    ...(bound.host === null && bound.several ? [`the sockets of several providers (${bound.several.join(", ")}) are found, and repo-host@1 allows only one, so agentd starts no work. Remove all but one of them with sudo abox ext remove`] : []),
    ...(bound.host === null && !bound.several ? [`no repo host is installed (repo-host@1), so agentd starts no work. ${ADD_ONE}`] : []),
    ...(bound.host !== null && bound.sources.length === 0 ? ["no event source is found (trigger@1): agentd discovers no work"] : []),
  ];
}

/** The providers' ids agentd holds until a reload. */
export function boundOf(found: AgentdProviders): Bound {
  return { host: found.host?.provider ?? null, sources: found.sources.map((source) => source.provider), ...(found.several ? { several: found.several } : {}) };
}

/** What agentd says of its providers while paused, as it would running: the contract it waits for, and why. */
export function providersSay(dir: string = providersDir()): { waiting?: string; warnings?: string[] } {
  const bound = boundOf(agentdProviders(dir));
  const harness = harnessSocket(dir) !== null;
  const warnings = [...(harness ? [] : [NO_HARNESS]), ...boundWarnings(bound)];
  const waiting = !harness ? "agent-harness@1" : bound.host === null ? WAITS_FOR : null;
  return { ...(waiting !== null ? { waiting } : {}), ...(warnings.length > 0 ? { warnings } : {}) };
}
