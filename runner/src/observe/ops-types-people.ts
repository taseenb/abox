/**
 * Results of the admin helper's people operations (cli/internal/ops/people.go and
 * repoflow/people.go), split from `ops-types.ts`. Dependency-free like `types.ts`: only types.
 */
import type { OpPlanned } from "./ops-types.js";
import type { RefusalView } from "./types.js";

/** A person on a list: a name and the ids (`SOURCE:HANDLE`, then `#ACCOUNT` when fixed to one) the person acts with. */
export interface OpPerson {
  name: string;
  ids: string[];
}

/** One list: the box's (no project) or a project's own; `deployed`: the deployed configuration holds the same list. */
export interface OpPeopleListEntry {
  project?: string;
  people: OpPerson[];
  deployed: boolean;
}

/**
 * people.list: the box's list first, then each project's own; `refusals`: agentd's recent refusals,
 * newest first, present only when any (the op runs as root, which reads them).
 */
export interface OpPeopleList {
  file: string;
  lists: OpPeopleListEntry[];
  refusals?: RefusalView[];
}

/** people.add's plan: `note` says what a project's new list changes (it replaces the box's there). */
export interface OpPeopleAddPlanned extends OpPlanned {
  note?: string;
}
