/**
 * The registry's facts (`contracts/NAME@MAJOR/contract.json`), imported with the runner as the CLI embeds them: a
 * contract's transport (a socket systemd holds, reached through the group `abox-SLUG`, or a URL), its revision and its
 * optional operations (those a provider may lack). The core names the contracts it
 * consumes; what each one is, is its contract.json's alone (the CLI reads the same keys: `cli/internal/contract`).
 */
import agentHarness from "../../contracts/agent-harness@1/contract.json" with { type: "json" };
import events from "../../contracts/trigger@1/contract.json" with { type: "json" };
import memory from "../../contracts/memory@1/contract.json" with { type: "json" };
import repoHost from "../../contracts/repo-host@1/contract.json" with { type: "json" };
import runState from "../../contracts/run-state@1/contract.json" with { type: "json" };

interface ContractFacts {
  name: string;
  transport: "socket" | "url";
  /** A socket contract's group, `abox-SLUG`; absent for a URL contract. */
  group?: string;
  revision: number;
  /** The operations a provider may lack (`optional`; none when the key is absent). */
  optional: string[];
  /** `core`: the core provides it (agentd serves it, an extension's service may consume it); absent: an extension. */
  provided_by?: "core";
}

const GROUP_PREFIX = "abox-";

/**
 * A contract.json's facts, checked (`file` names it in the refusal): transport socket (with its group, `abox-SLUG`)
 * or url, revision 1 or more, optional a list of the contract's operations. A registry file without them is the
 * release's own fault, so it throws.
 */
export function factsOf(raw: unknown, file: string): ContractFacts {
  const c = (raw ?? {}) as {
    name?: unknown;
    transport?: unknown;
    group?: unknown;
    revision?: unknown;
    optional?: unknown;
    operations?: object;
    provided_by?: unknown;
  };
  const optional = c.optional ?? [];
  if (typeof c.name !== "string") throw new Error(`${file}: no name`);
  if (c.transport !== "socket" && c.transport !== "url") throw new Error(`${file}: transport ${String(c.transport)} is not socket or url`);
  if (c.transport === "socket" && !(typeof c.group === "string" && c.group.startsWith(GROUP_PREFIX))) {
    throw new Error(`${file}: a socket contract's group ${String(c.group)} is not ${GROUP_PREFIX}SLUG`);
  }
  if (typeof c.revision !== "number" || !Number.isInteger(c.revision) || c.revision < 1) throw new Error(`${file}: revision ${String(c.revision)} is not 1 or more`);
  if (!Array.isArray(optional) || optional.some((op) => typeof op !== "string" || !Object.hasOwn(c.operations ?? {}, op))) {
    throw new Error(`${file}: optional ${JSON.stringify(optional)} is not a list of the contract's operations`);
  }
  if (c.provided_by !== undefined && c.provided_by !== "core") throw new Error(`${file}: provided_by ${String(c.provided_by)} is not core`);
  if (c.provided_by === "core" && c.transport !== "socket") throw new Error(`${file}: a core contract's transport is socket`);
  const group = typeof c.group === "string" ? { group: c.group } : {};
  const core = c.provided_by === "core" ? { provided_by: "core" as const } : {};
  return { name: c.name, transport: c.transport, ...group, revision: c.revision, optional: optional as string[], ...core };
}

/** Every registry contract's facts, by name. */
export const REGISTRY: ReadonlyMap<string, ContractFacts> = new Map(
  [agentHarness, events, memory, repoHost, runState].map((raw) => [raw.name, factsOf(raw, `contracts/${raw.name}/contract.json`)]),
);

/** Contract `name`'s facts; a name not in the registry throws. */
export function contractFacts(name: string): ContractFacts {
  const facts = REGISTRY.get(name);
  if (facts === undefined) throw new Error(`${name} is not one of abox's contracts`);
  return facts;
}

/** A socket contract's slug, its providers' folder (`/run/abox-svc/SLUG`): its group without `abox-`. */
export function socketSlug(name: string): string {
  const facts = contractFacts(name);
  if (facts.transport !== "socket" || facts.group === undefined) throw new Error(`${name} is served on a URL, not on a socket`);
  return facts.group.slice(GROUP_PREFIX.length);
}

/** `operation` is one of contract `name`'s optional operations. */
export function isOptional(name: string, operation: string): boolean {
  return contractFacts(name).optional.includes(operation);
}
