import roles from "@brand/roles.json";

/**
 * The roles' names as a person reads them: brand/roles.json's `name`, lower case, the same at every width. The ids
 * (`triage`, ...) are only keys.
 */
export const ROLE_NAMES: Readonly<Record<string, string>> = Object.fromEntries(roles.roles.map((r) => [r.role, r.name]));

/** A role's name, or the id as it is for an agent abox does not know (an extension's). Only the table's own keys are
 * names: a ledger's agent may be "__proto__" or "constructor", which a plain object answers from its prototype. */
export const roleName = (id: string): string => (Object.hasOwn(ROLE_NAMES, id) ? ROLE_NAMES[id] : undefined) ?? id;

/** An agent's name: its role's when it has one, else its own id ("session" for none). */
export const agentName = (agent: string | null): string => (agent === null ? "session" : roleName(agent));
/** The same with the number of its session in the task, where a lead handed off: "lead, session 2". */
export const sessionName = (agent: string | null, session?: number): string => (session === undefined ? agentName(agent) : `${agentName(agent)}, session ${session}`);
