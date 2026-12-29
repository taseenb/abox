# abox — agent configuration directory

This page describes `/etc/abox`, the box's deployed configuration. The folder is root's. The service account can read
it but not change it. The page itself is `/opt/abox/config/abox-README.md`.

- `/etc/abox/config.json` is the deployed configuration. It holds the repositories, the people list, the models and the
  limits. abox reads only the repositories listed here. Each entry sets the base branch, the setup and test commands,
  `timeout_min`, `enabled` and `max_parallel_runs`. agentd reloads the file when it changes.
- An optional `projects` list groups repositories under a name (`abox project`). An issue on a member starts one task for
  the whole project. The task opens one draft pull request for each repository that changed.
- `/etc/abox/web/grants/` holds the web UI's login links, one file for each unused link. Only root can create one.

## Trigger and discovery

`abox-agentd.service` is a long-lived daemon. It reads the comments of the listed repositories about once a minute. It
reads a repository with an active thread more often, up to every 15 seconds.

A line that starts with `/abox` starts work. The config key `mentions.prefix` changes that word. The person who wrote
the comment, or who edited it last, must be on the box's people list (`sudo abox people add`). An empty list admits
nobody. A project can have a list of its own, which replaces the box's list for its repositories.

- `/abox` alone means "do what the issue asks". Text after it is guidance.
- The reserved words are `plan`, `go`, `stop`, `retry`, `pause`, `resume`, `status` and `help`. The options are
  `model=`, `variant=`, `harness=`, `budget=` and `gates=`.
- A `/abox` line in an issue's body counts once, when the issue is opened or when an edit soon after adds the line. The
  body of a pull request never counts.
- A `/abox` line inside a code block or a quote does not count. abox ignores the comments of bot accounts.
- After a task starts, abox also reads the plain comments of the listed people on its thread. A plain comment can start
  paid work too, such as a correction of the open pull request or a change to the plan.
- An admin of the box can retry, resume or approve a task with `sudo abox retry`, `sudo abox resume` and `sudo abox tasks go`, or
  in the web UI. The people list does not apply to these.
- Assigning an issue does nothing.
- On a box that uses a personal token, abox ignores the comments of the token's account. A box with its own App has no
  such limit.

agentd talks to each installed harness through a local socket. The harness's extension owns the harness's units.

`abox-web.service` is the web UI on `127.0.0.1:49381`, on an account of its own. `sudo abox web` prints a one-time login
link and the SSH tunnel command. The web UI can control tasks and standby, and it can change the configuration, the
credentials, the models and the extensions. A root helper makes each change and logs it in `/var/log/abox/admin.jsonl`.

## Limits

- `limits.max_cost_per_run_usd` (2 by default) is the budget of one run, not of the whole task. Each start, retry,
  correction and answer to abox's questions gets a new budget, so a task with several corrections can cost several times
  this limit. A resume continues with the same budget. A plan, a build or a correction above the budget hands off and
  waits for `/abox resume budget=+N`. The handoff can spend about a quarter of the budget more, or $0.50 if that is
  higher. A triage or a delivery above the budget is blocked.
- `limits.max_cost_per_day_usd` (15 by default) is the limit of a UTC day. At the limit no new work starts, and the work
  in progress waits or is blocked.
- `0` turns either limit off. Neither limit can stop a model that has no price, because abox cannot count its cost. The
  limits on time and sessions (`limits.max_run_min`, `timeout_min`, `limits.max_sessions`) still apply to it.
- `limits.trail_retention_days` (30 by default) is how many days abox keeps the run trails that the web UI shows. `0`
  keeps them forever.
- `limits.trail_max_mb` (1024 by default) is the most disk space the trails use together, in MB. `0` means no limit.

The limits are in the admin's `~/.abox/config.json`. Deploy a change with `sudo abox config sync`. A comment cannot change
these values. A person on the people list can still give one task more budget. `/abox resume budget=+N` adds 1 to 100 dollars.
`/abox go budget=N` approves a plan with a budget of 1 to 500 dollars. `/abox go` alone approves the plan's own estimate,
which can also be up to 500 dollars. Read the estimate in the plan's comment first. A plan with no estimate gets
`limits.max_cost_per_run_usd`. One budget covers all the phases of a plan. A retry of a blocked or stopped phase spends what is left of it. The day's limit still applies.

## Standby

Create `/etc/abox/STANDBY` (root-owned) to stop new work without stopping
the unit. The daemon checks the file once per tick and writes a `paused` status:

```bash
sudo abox standby on
sudo abox standby off
```

Standby does not interrupt a session that is already running. The session keeps working, and spending. abox does not
check its budget and delivers nothing until standby is off. To end the task, run `sudo abox stop TASK`, which also works
on standby. abox does not read a `/abox stop` comment until standby is off.

After more than an hour on standby, `sudo abox standby off` asks whether to read or skip the comments made meanwhile.
The options `--read` and `--skip` answer it.

## Labels

| Label | Meaning |
|---|---|
| `agent:working` | a run is active, or the task is queued; informational |
| `agent:waiting` | the task waits for answers, a yes or no, budget, or a plan's approval. A plain reply answers or changes the plan. `/abox go` approves the plan or takes the recommended answers. `/abox resume budget=+N` adds budget |
| `agent:paused` | a person paused the task, or it used its sessions (`limits.max_sessions`); comment `/abox resume` to continue |
| `agent:review` | a draft pull request is open and waits for a human or a correction |
| `agent:blocked` | a failure or a limit stopped the run; comment `/abox` or `/abox retry` to try again |

The labels show a task's state. They do not start work. What a `/abox` comment does depends on that state. When agentd
starts and finds a working task that has no run, it blocks the task, and the label becomes `agent:blocked`. A person
merges every pull request.

## Removal

`sudo abox uninstall` shows its plan and asks once. `--dry-run` only prints the plan. It removes `/etc/abox`, the units,
every installed extension, abox's program folder (`/opt/abox`), and abox's accounts **with their homes**. The homes hold
the agents' clones, the person's work (`~abox-dev/work`) and the run history. Save what you need first:

- `sudo abox backup --out DIR` saves the run history in `DIR`. Without `--out` the backup goes to `/var/backups/abox`,
  which `--purge-data` and `--purge-all` delete.
- `--keep-workspace DIR` copies the clones to `DIR` and the person's work to `DIR/person`. `DIR` must not exist yet.
- `--keep-account` keeps the accounts and their homes.

By default the uninstall keeps the extensions' data, the backups, the credentials you gave to the extensions, the
credentials kept with that data, the logs and `~/.abox`. It also keeps the packages that abox installed. It never
deletes a credential that abox found on the box and did not create, not even with `--purge-all`. `--keep-credentials`
keeps every sealed credential. It records what it kept in `/var/lib/abox/retained.json`, except `~/.abox`. It never
removes a Docker engine that was on the box before abox.

These options delete more:

- `--purge-data`: the extensions' data, images and credentials, the backups and the upgrade snapshots.
- `--purge-logs`: the logs.
- `--purge-config`: `~/.abox`.
- `--purge-packages`: the other packages that abox installed.
- `--purge-all`: all four.

The uninstall removes the `abox` command too. To delete everything recorded in `retained.json` later, the logs included,
run `sudo ./uninstall.sh --purge-retained` from a release tree. Copy the logs first if you need them.
