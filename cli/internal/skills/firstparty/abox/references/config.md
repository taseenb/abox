# config.json, key by key (abox __VERSION__)

`~/.abox/config.json` on the client is the configuration the box runs (`/etc/abox/config.json` its deployed copy). Edit it, then `abox config sync` sends it to the box and applies it; `abox config edit` edits the box's copy; `abox config validate` checks it. Any key not below is refused, with its JSON path. In a key, `[]` is each item of a list, `ID` and `KEY` any name, `HARNESS` the harness extension's id (`abox status` names it). Generated from the configuration's type.

| Key | Type | What |
|---|---|---|
| `schema_version` | number | the file's schema; `abox install` writes it, never edit it |
| `admin_user` | string | the box's admin account (the one that ran the install); written by the install |
| `repos` | list of objects | the repositories the box serves, one entry each; managed with `abox repos add`, `repos set`, `repos remove` |
| `repos[].slug` | string | `owner/name`, the repository; listed once |
| `repos[].base` | string | the branch the pull requests target (a valid git branch name) |
| `repos[].setup` | list of strings | the commands that prepare the clone (its dependencies), run in order before `test` |
| `repos[].test` | list of strings | the commands that check a change, run in order; a run delivers only when they pass |
| `repos[].timeout_min` | number | a run's time limit in minutes (more than 0); past it the run times out |
| `repos[].enabled` | boolean | `false` keeps the repository configured but takes no new work for it |
| `repos[].max_parallel_runs` | number | how many runs of this repository may go at once, 1 to 4 (default 1), never more than the box's |
| `repos[].harness` | string | the harness its runs start on when the task names none (an installed harness's id); default its project's, else the box's default |
| `repos[].new_thread_hint` | boolean | `false`: a new issue with no command gets no reply saying how to start (default `true`) |
| `repos[].handoff_tokens` | number | the context size (tokens) at which the lead hands off to a fresh session: 20000 to 2000000 (default 300000; at most 70% of the model's window) |
| `repos[].plan_first` | boolean | `true`: a command with no verb that starts a task plans first, as `plan` (default `false`) |
| `repos[].plan_folder` | string | the folder of the plan files on the branch: a relative path, no `..`, not `.git` (default `plans`) |
| `repos[].keep_plan` | boolean | `false`: the last phase's commit removes the plan's folder (default `true`: kept in the merged pull request) |
| `projects` | list of objects | optional: repositories worked on together, one entry each; a repository is in at most one project |
| `projects[].name` | string | the project's name: 2 to 32 of a-z, 0-9 and -, starting with a letter; no abox command word, harness alias verb or repository's name |
| `projects[].repos` | list of strings | its repositories: one or more of `repos[]`, each listed once |
| `projects[].max_parallel_runs` | number | how many of the project's runs may go at once, 1 to 4 (default 1) |
| `projects[].timeout_min` | number | a run's time limit in minutes (more than 0); default the largest of its repositories' |
| `projects[].harness` | string | the harness its runs start on when neither the task nor the repository names one (an installed harness's id); default the box's |
| `projects[].people` | list of objects | optional: the project's own people list, which replaces the box's for its repositories (as `people`) |
| `projects[].people[].name` | string | the person's name (as `people[].name`) |
| `projects[].people[].ids` | list of strings | the person's ids (as `people[].ids`) |
| `projects[].handoff_tokens` | number | the project's `handoff_tokens` for its tasks, as a repository's (default 300000) |
| `projects[].plan_first` | boolean | the project's `plan_first` for its tasks; set, it replaces its repositories' (default `false`) |
| `people` | list of objects | who may start, steer or stop a run: one entry per person; nobody else is acted on (empty: nobody); `abox doctor` warns when nobody is listed |
| `people[].name` | string | the person's name: 1 to 64 printable characters |
| `people[].ids` | list of strings | the person's ids, one or more: `<source>:<handle>` (the source's id and the person's login there), compared without case; an id is listed once |
| `bindings` | list of objects | links a source's channel to a repository or a project, for the messages that name none (a chat's); a channel is bound once per source |
| `bindings[].source` | string | the source's id: a-z, 0-9 and - |
| `bindings[].channel` | string | the channel's id in the source: 1 to 200 printable characters |
| `bindings[].repo` | string | the repository its messages are for (owner/repo); set this or `project` |
| `bindings[].project` | string | the project its messages are for (its first repository is the task's home); set this or `repo` |
| `mentions` | object | how a comment starts or steers work |
| `mentions.prefix` | string | the comment prefix (default `/abox`): `/` and a lowercase word |
| `providers` | object of objects by id | the model providers' settings by provider id; a catalog provider needs none (its key: `abox provider login`) |
| `providers.ID.settings` | object | a custom provider's settings |
| `providers.ID.settings.baseURL` | string | a custom provider's endpoint |
| `providers.ID.models` | object of objects by key | a custom provider's models by key |
| `providers.ID.models.KEY.modelID` | string | the model's id at the provider |
| `providers.ID.models.KEY.name` | string | the model's name as shown |
| `providers.ID.models.KEY.limit` | object | the model's token limits |
| `providers.ID.models.KEY.limit.context` | number | the context window, in tokens |
| `providers.ID.models.KEY.limit.input` | number | the most input tokens |
| `providers.ID.models.KEY.limit.output` | number | the most output tokens |
| `providers.ID.models.KEY.cost` | object | the model's price in USD per million tokens: what the budgets count |
| `providers.ID.models.KEY.cost.input` | number | per million input tokens |
| `providers.ID.models.KEY.cost.output` | number | per million output tokens |
| `providers.ID.models.KEY.cost.cache` | object | the cache's prices |
| `providers.ID.models.KEY.cost.cache.read` | number | per million tokens read from the cache |
| `providers.ID.models.KEY.cost.cache.write` | number | per million tokens written to the cache |
| `providers.ID.env` | list of strings | the variable names that carry the provider's key, overriding the catalog's; never a reserved name |
| `limits` | object | the spend and work limits |
| `limits.max_fix_loops` | number | review rounds before the lead must stop and deliver (default 2; `0` disables) |
| `limits.max_cost_per_run_usd` | number | the most one run may cost in USD (default 2; `0` disables); a signed-in harness is unpriced |
| `limits.max_cost_per_day_usd` | number | the most abox may spend in one UTC day across every repository (default 15; `0` disables) |
| `limits.trail_retention_days` | number | days a run's trail is kept (default 30; `0` keeps them) |
| `limits.trail_max_mb` | number | the size cap of all trails together (default 1024; `0` disables) |
| `limits.max_parallel_runs` | `"auto"` or number | runs the box carries at once: `"auto"` (default, from the cores, memory and disk) or 1 to 16 |
| `limits.max_builders_per_run` | number | builders a run's lead may run at once, 1 to 6 (default 1) |
| `limits.stall_min` | number | minutes an agent turn may stay silent before abox interrupts it and nudges the agent once, then blocks the run (default 10; fractions allowed; `0` disables) |
| `limits.stall_nudge` | boolean | whether a silent turn is nudged once before its run is blocked (default `true`; `false` blocks at the first window) |
| `limits.max_run_min` | number | the most minutes one run may take from its start (default `0`: no limit) |
| `limits.max_sessions` | number | the most sessions a task may use before it pauses (default 50) |
| `limits.max_question_rounds` | number | the question rounds a task may ask, triage and the lead together: 0 to 10 (default 5; `0`: none) |
| `extensions` | object of objects by id | the installed extensions by id, each with its options (`{}` for the defaults); managed with `abox ext add`, `ext set`, `ext remove` |
| `extensions.ID` | object | an extension's options, as its manifest declares them (`abox ext set ID KEY=VALUE`) |
| `backup` | object | the whole-box backup |
| `backup.scheduled` | boolean | the nightly backup (default `true`); `false` turns it off |
| `harness` | string | the box's default harness: the id of a harness under `extensions`; the first harness's `abox ext add` sets it, `abox harness default ID` changes it |
| `extensions.HARNESS.models` | object | the harness's models (HARNESS: the harness extension's id, which `abox status` names); set with `abox model set` |
| `extensions.HARNESS.models.default` | model reference | the default model (`provider/model`, or `provider/model#variant`): every role without its own; no work starts without one |
| `extensions.HARNESS.models.small` | model reference | the small model: session titles, and an extension's model when it has none of its own; unset: the default |
| `extensions.HARNESS.models.abox` | model reference | the abox agent's model, the one `abox ask` uses; unset: the default |
| `extensions.HARNESS.models.roles` | object of model references by role: triage, lead, builder, reviewer, explorer | a model per role (`abox model set --role ROLE`); a role without one runs on the default |
