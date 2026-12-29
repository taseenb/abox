/**
 * Results and arguments of the admin helper's repository and project operations (cli/internal/ops/repos.go and
 * projects.go), split from `ops-types.ts`. Dependency-free like `types.ts`: only types.
 */

export interface OpRepo {
  slug: string;
  entry: {
    slug: string;
    base?: string;
    setup?: string[];
    test?: string[];
    timeout_min?: number;
    enabled?: boolean;
    max_parallel_runs?: number;
    /** The harness its runs start on, absent when it names none (its project's, else the default). */
    harness?: string;
    /** agentd's keys, each absent when not set (agentd's default): a hint on a new issue (on), */
    new_thread_hint?: boolean;
    /** a bare command plans first (off; a project's value wins), the plan kept at delivery (on), */
    plan_first?: boolean;
    keep_plan?: boolean;
    /** the plan's folder (`plans`), the lead's context at which it hands off (300,000; a project's value wins). */
    plan_folder?: string;
    handoff_tokens?: number;
  };
  values: number;
  deployed: boolean;
  visibility?: string;
  /** The project the repository is in (projects[]), absent when none. */
  project?: string;
}

export interface OpRepos {
  file: string;
  repos: OpRepo[];
}

/** repos.set's fields (ops/repos.go RepoSetFields): absent unchanged; an empty list clears the commands; harness ""
 * removes the repository's own; null removes max_parallel_runs and puts agentd's five keys back to their defaults. */
export interface OpRepoSetFields {
  base?: string;
  setup?: string[];
  test?: string[];
  enabled?: boolean;
  timeout_min?: number;
  max_parallel_runs?: number | null;
  harness?: string;
  new_thread_hint?: boolean | null;
  plan_first?: boolean | null;
  keep_plan?: boolean | null;
  plan_folder?: string | null;
  handoff_tokens?: number | null;
}

/** A project (projects[], ops/projects.go): its members as repos[] writes them; numbers as written. */
export interface OpProject {
  name: string;
  repos: string[];
  max_parallel_runs?: number;
  timeout_min?: number;
  /** timeout_min, else the largest of its members' (absent when none is configured). */
  effective_timeout_min?: number;
  /** The harness its runs start on, absent when it names none (the default). */
  harness?: string;
  /** The deployed configuration holds the project with the same members and fields. */
  deployed: boolean;
}

export interface OpProjects {
  file: string;
  projects: OpProject[];
}
