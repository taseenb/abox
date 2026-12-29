---
title: Upgrade, update, uninstall
description: "Update your client and the box to a new release, upgrade a box on its own, and remove abox from a box."
sidebar:
  order: 5
---

`abox update` moves your laptop and the box to a new release in one command. `abox upgrade` upgrades a box alone. `abox uninstall` removes abox from a box.

**Prerequisites:** an installed box and the client ([Install a box](/docs/installation/install-a-box/)).

## Update the client and the box

From your laptop:

```sh
abox update --dry-run
abox update
```

`abox update` finds the newest release for this machine, checks the download against the release's `SHA256SUMS`, runs it once, and swaps it in. The old binary stays as `abox.prev`. Then it upgrades the box to the same release. First it shows the box's plan and asks a question. It shows each step on one line:

```text
✓ Downloaded abox 0.44.1 · verified
✓ Replaced /home/you/.local/bin/abox · the previous kept as abox.prev
```

The box's upgrade follows, as shown [below](#what-an-upgrade-prints). With no box, the update ends by telling you that abox was updated here from 0.44.0 to 0.44.1, and that `abox update --rollback` puts the previous version back.

If you answer no, or the box's upgrade fails, your laptop stays on the new release and the box on its old one. Run `abox update` again, or `abox update --rollback`.

Options:

| Option | What it does |
|---|---|
| `--version VERSION` | A release you name instead of the newest |
| `--dry-run` | Show what would change, and change nothing |
| `--client-only` | Update this machine only, not the box |
| `--rollback` | Put `abox.prev` back (this machine's binary only) |
| `--yes` | Skip the question before upgrading the box |

With `--version`, you can name a release older than your client's. This is a downgrade. abox downgrades the box first, and then this machine. If the box refuses, nothing changes on this machine.

You can also run `sudo abox update` on the box itself. It downloads the release there and upgrades that box. It takes `--version` and `--dry-run`, but not `--rollback`, `--client-only` or `--yes`.

abox never checks for updates by itself.

## Upgrade a box alone

```sh
abox upgrade --release VERSION --dry-run
abox upgrade --release VERSION
```

Use `--source DIR` instead of `--release VERSION` to upgrade from a checkout, and use `--yes` to skip the question. The box first takes a snapshot of its tool tree, configuration, units and the extensions' data. If the upgrade fails, the box restores them itself.

`--release` also accepts an older release, down to 0.44.0. A later release may raise that limit, because its configuration can be newer than what the older one reads. The box refuses before anything changes.

The box also refuses an upgrade, including a dry run, while a run is in progress. This applies to the box step of `abox update` too. The message is `A run is in flight. Wait for it, or run sudo abox stop TASK, then upgrade.`

### What an upgrade prints

The upgrade prints one line for each step. The box's plan comes first, then the question, then the upgrade:

```text
✓ Checked my-box · abox 0.44.0
✓ Downloaded abox v0.44.1 · checked against its SHA256SUMS
✓ Sent abox 0.44.1 to my-box · 812 files, 21MiB packed
✓ Preflight · 17 ok, 2 planned
upgrade plan
  from:        abox 0.44.0 (/opt/abox)
  to:          abox 0.44.1 (/tmp/abox-upgrade.k3j9x2)
  snapshot:    /var/lib/abox/upgrades/<UTC-stamp>/{etc,tree,units,data,ext}
  rollback:    automatic: the tree, the configuration, the units and the data of the extensions that the upgrade changed
  doctor:      runs as the installer's last step
Upgrade my-box from abox 0.44.0 to abox 0.44.1? [y/N] y
✓ Snapshot · /var/lib/abox/upgrades/20261204T091500Z
✓ Accounts · abox, abox-agent, abox-dev, abox-web
✓ Host packages
✓ Tool tree · Node 26.15.1
✓ Runtime check
✓ Models
✓ Credentials
✓ Agent services
✓ Web UI · 127.0.0.1:49381
✓ Admin configuration
✓ Credential check
✓ Final check
✓ Units started
abox 0.44.0 -> 0.44.1 on this box. The snapshot is kept for a rollback.
Next: abox -b my-box doctor
```

The preflight's line appears once, with the plan. The output ends with one next step, in the form that fits where you ran the command: `abox -b my-box doctor` from your laptop, or `sudo abox doctor` on the box. A `!` line is a warning to act on. The box's upgrade log, `/var/log/abox/upgrade-<timestamp>.log`, always holds everything that the upgrade did. `-v` prints the log on your terminal as it is written.

A failed upgrade tells you what it did about the failure. It shows the step that failed, the rollback's result, the snapshot, the last lines that the failing step wrote under `Details:`, the log, and what to run next:

```text
✗ Installing abox 0.44.1 failed
✓ Rolled back to abox 0.44.0
The upgrade failed. abox 0.44.0 is back as it was. Snapshot: /var/lib/abox/upgrades/20261204T091500Z
Details:
E: Unable to locate package rsync
abox: could not install the packages ca-certificates curl git rsync gnupg apt-transport-https libatomic1 nftables
Full log: abox -b my-box logs (/var/log/abox/upgrade-20261204T091500Z.log)
Next: abox -b my-box doctor
```

`Details:` shows at most the last 10 lines of the failing step. When the step wrote more, the heading is `Details (the last 10 of N lines):`. `-v` prints the details as they come, so there is no `Details:` block. After the upgrade ends, failed or not, `abox -b my-box logs` shows the upgrade's own full log. If the rollback itself fails, the line is `✗ Rollback incomplete`, and the output lists the folders to copy back after you stop the abox units. They are the tool tree, the configuration, the units, and the extensions' folder if the snapshot has one.

## Uninstall

Look at the plan first. From your laptop, the command acts on your default box. On the box itself, run it with sudo.

```sh
abox uninstall --dry-run
```

The plan lists what goes and what stays. The dry run then ends with `Dry run: nothing was changed. Add -v to list each removal.`:

```text
Uninstall plan
  remove  the accounts abox, abox-agent, abox-dev and abox-web, with their homes
  remove  the extensions claude-code, github and hindsight
  remove  the tool tree /opt/abox, the configuration /etc/abox and abox's 9 units
  remove  the credentials abox sealed, but those kept with an extension's data
  keep    the extensions' data and their credentials (revoke those where they were made)
  keep    the backups /var/backups/abox and the upgrade snapshots /var/lib/abox/upgrades
  keep    the logs /var/log/abox
  keep    the admin's configuration /home/admin/.abox
```

Without `--dry-run`, on a terminal, the uninstall shows the same plan and asks once: `Uninstall abox from this box?` The default is no. `--yes` answers it. With no terminal, the uninstall asks nothing, but removing the workspace clones, the work of the person's account or the data (`--purge-data`) still needs `--yes`. The uninstall then prints one line for each phase. It ends by telling you that abox is uninstalled and that `/var/lib/abox/retained.json` records what it kept.

By default the uninstall removes the accounts with their homes, the tool tree, the configuration and the units. The homes hold the tasks' state, the run history, the harnesses' sessions, and the images and containers of the agents' own Docker. To keep the state and the history, run `abox backup` first.

The uninstall **keeps** the extensions' data outside those homes (such as Memory's), a last archive of each extension that can back up its data, the backups, the upgrade snapshots, the logs, the box's skills (the skills folder in `/var/lib/abox`), the record of the last config sync, the kept credentials and `~/.abox` (your `config.json` and the admin trees). It also keeps the packages that abox installed, other than an extension's own. It records what it kept in `/var/lib/abox/retained.json`, except `~/.abox`.

To remove what the uninstall kept, run this later on the box. The installed `abox` is gone by then, so the command runs from a release that you download and unpack ([how](/docs/installation/#the-box)):

```sh
sudo ./uninstall.sh --purge-retained
```

This deletes the data, the credentials, the backups, the snapshots, the skills and **the logs**. Copy the logs first if you need them. It leaves `~/.abox` and the packages: delete `~/.abox` by hand, or give the uninstall `--purge-config` and `--purge-packages` from the start.

The script runs the release's own `abox purge-retained`. It shows the plan, `Purge plan: what the uninstall kept`, and on a terminal it asks once: `Remove what the uninstall kept?` Add `--yes` to skip the question, or `--dry-run` to print the plan and change nothing. It ends with `The admin's ~/.abox, the packages abox installed, the accounts and the adopted credentials stay, if the uninstall kept them.` While abox is installed on the box, the purge is refused, because the install uses the data that an earlier uninstall kept.

The box stays registered on your laptop. Run `abox remove BOX` to forget it. To install it again, run `abox install` with the same destination: the install uses the configuration, the credentials and the data that the uninstall kept. The tasks and the run history come back only from a [backup](/docs/how-to/backup-and-restore/).

These options belong to the uninstall itself:

| Option | What it removes or keeps |
|---|---|
| `--purge-data` | Also the extensions' data, the backups, the upgrade snapshots, the skills folder and the config sync record (needs `--yes`) |
| `--purge-logs` | Also the logs |
| `--purge-config` | Also `~/.abox` (your `config.json` and the admin trees) |
| `--purge-packages` | Also the packages abox installed (the plan lists them) |
| `--purge-all` | All of the `--purge-*` options |
| `--keep-account` | Keep abox's accounts, with their homes and the workspace clones |
| `--keep-credentials` | Keep every sealed credential |
| `--keep-workspace DIR` | First copy the workspace clones to DIR, and the work of the person's account to `DIR/person`. DIR must not exist yet. Without this option, removing them needs `--yes` |

The [uninstall reference](/docs/reference/cli/abox/#abox-uninstall) lists every option.

To remove the client from your laptop, run `abox lock`, then delete `~/.local/bin/abox`, `~/.local/bin/abox.prev`, `~/.local/share/abox` and `~/.config/abox`. Your configuration is in `~/.abox`: delete it too if you no longer need it.

**Next:** [How-to](/docs/how-to/)
