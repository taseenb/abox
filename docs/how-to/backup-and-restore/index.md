---
title: Back up and restore
description: "Make an archive of the whole box, rely on the nightly backup, and put a box back from an archive."
sidebar:
  order: 11
---

`abox backup` writes one archive of the box. `abox restore` puts a box back from one.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)).

## Make a backup

```sh
abox backup
abox backup --out DIR
abox backup --skip ID
```

The archive is `abox-YYYYmmddTHHMMSSZ.tar.gz`, with a `.sha256` file beside it. By default both go into `/var/backups/abox/`, which keeps only the newest archive. With `--out DIR`, nothing is deleted. `--skip ID` leaves out the data of an extension that has a backup. If the folder does not have enough room, or an extension's data cannot be backed up, abox writes nothing. It then names `--out` or `--skip ID`.

A backup asks no questions. It prints one line for each part, then the location of the archive:

```text
✓ extension opencode's data
✓ abox's data
Archive: /var/backups/abox/abox-20261204T033000Z.tar.gz (21.4 MiB) · keep a copy off the box
```

An extension that can back up its data but has none gets a `!` line instead. `-v` prints what each part did.

The archive holds:

- your configuration, prompts and admin files;
- the skills you added;
- the instance manifest, and the extensions installed from outside abox;
- agentd's state, ledger and trails, and each task's handoffs and decision log;
- the sealed credentials, as they are;
- the data of the extensions that can back it up: Memory, Claude and OpenCode. For a harness, this is its sessions: Claude's sessions or OpenCode's databases. The questions that you asked with `abox ask` are part of the sessions. A restore stops the harness's service, replaces the sessions and keeps the ones it replaced.

It leaves out the logs, the login grants and the agents' clones of your repositories, which are made again. Work that was never pushed is not in the archive: the kept work of a paused, waiting, blocked or stopped task. It also leaves out everything of your own sessions: the folders in `~abox-dev/work`, with any work you have not pushed, and your conversations. Before you move to another box, let the open tasks finish and push your sessions' work with `abox push` ([Push the work](/docs/how-to/sessions/#push-the-work)). A restored task forgets kept work that the box does not have, so its retry or resume runs without it. The credentials that the box generates itself are not in the archive either. The box makes them again. Docker's containers, images and volumes and mise's tools are not in the archive.

A restore puts your skills back. A skill in the archive replaces the box's skill of the same name, and the replaced one is kept in `/var/backups/abox/`. The box's other skills stay. An archive made before abox kept skills in it has none: `abox restore ARCHIVE --dry-run` lists the parts, and `abox/skills` is that part. After a restore of such an archive to a new box, add them again with `abox skills add PATH`, before any `abox skills sync`: a sync would take the missing skills as removed and remove them from your folder too.

An archive is of no use if the box's disk fails, so copy it to another machine. The files belong to root. This copies them into the admin's home, then to your laptop:

```sh
ssh -t admin@box.example.com "sudo sh -c 'install -m 600 -o admin /var/backups/abox/abox-*.tar.gz* /home/admin/'"
scp 'admin@box.example.com:abox-*.tar.gz*' .
```

Copy the `.sha256` file with the archive, and keep both names. A restore refuses an archive without it. To restore on another box, copy both files into the admin's home there. `abox restore` then offers the archive.

**Keep your keys somewhere else too.** The credentials in the archive are sealed with a key of the machine they were made on. On another computer, or after you reinstall the system, they do not open. Keep your provider keys, your GitHub credential and your repositories' secrets in a safe place outside the box. After such a restore, set them again with `abox provider login`, `abox github setup` and `abox secret set OWNER/REPO NAME`. Claude's own sign-in is never in an archive. If Claude ran on it, also run `abox claude login`.

## The nightly backup

The timer `abox-backup.timer` runs `abox backup --scheduled` at about 03:30 in the box's time. It can start up to 30 minutes later, and a missed night runs at the next boot. If another abox command is changing the box, there is no backup that night.

The nightly backup holds the same parts as `abox backup`. The exception is data that an extension keeps out of the nightly run. The data of Memory and of the harnesses is included. To turn the nightly backup off, set this in your configuration and apply it:

```json
"backup": { "scheduled": false }
```

The doctor warns when there is no archive, or when the newest archive is older than 48 hours.

## Restore

Check the archive first, then restore:

```sh
abox restore --dry-run
abox restore
```

Both commands take an `ARCHIVE` argument. `--dry-run` checks the archive, shows what it holds and changes nothing. With several archives and no `ARCHIVE`, it asks which one. abox refuses an archive that a newer abox made. Upgrade the box first.

An archive in another folder, such as one you wrote with `--out`, is not offered. Name it as the `ARCHIVE`.

On a terminal, a restore with no `ARCHIVE` names the archive and asks once. If the box has several archives, in `/var/backups/abox/` and in the admin's home, it first asks `Which archive?` and lists them newest first, with the date, the abox version and the size. It then shows who made the archive and when, what is in it and what is not, and what the restore replaces. The restore replaces your configuration, prompts and admin files and each extension's data. The previous configuration is kept in `~/.abox/backups`, and the previous data of each extension in `/var/backups/abox/ID/before-restore-STAMP.tar.gz`. The question is `Restore it? Box on standby`. If you answer no, nothing changes.

If you name an `ARCHIVE`, or if there is no terminal, the restore asks nothing. With no terminal and no `ARCHIVE`, it uses the newest archive in `/var/backups/abox/`.

The restore prints one line for each part and ends by showing what to do next:

```text
✓ archive checked: /var/backups/abox/abox-20261204T033000Z.tar.gz
✓ box on standby, agentd stopped
✓ credentials
✓ the admin's configuration, prompts and admin files
✓ config sync
✓ extension opencode's data
✓ agentd's state
✓ agentd restarted
Restored; the box is on standby: abox doctor, then abox standby off
```

A restore leaves the box **on standby**. Check it, then turn standby off:

```sh
abox standby off
```

A credential comes back only if it is missing on this box and this machine can open it, which means that it was sealed on this machine and its system was not reinstalled. If the archive has a part that this abox does not restore, such as one an older abox wrote, the restore lists it at the end under `did not come back`.

## One extension

```sh
abox ext backup ID
abox ext restore ID
```

`abox ext backup` takes `--out DIR`. Without it, the archive goes to `/var/backups/abox/ID/` and stays there until you run `abox ext purge`. `abox ext restore` takes an `ARCHIVE` or a `DIR`. Without one, on a terminal with several archives, it asks which one. Otherwise it takes the newest archive that holds the extension's data: a whole-box one in `/var/backups/abox/`, or one of the extension's own in `/var/backups/abox/ID/` (from `abox ext backup`, or the final backup of a removal). To restore another one, name it. The `ARCHIVE` may also be a whole-box archive from `abox backup`.

A restore replaces all of the extension's data: what it learned or saved after the archive was made is not in it. So abox first backs up the data that are there, to `/var/backups/abox/ID/before-restore-STAMP.tar.gz`, and prints the command that undoes the restore:

```text
restore ok: hindsight from /var/backups/abox/hindsight/hindsight-20261201T020000Z.tar.gz
The data from before: /var/backups/abox/hindsight/before-restore-20261229T101500Z.tar.gz
To undo: sudo abox ext restore hindsight /var/backups/abox/hindsight/before-restore-20261229T101500Z.tar.gz
```

abox takes such an archive only when you name it or choose it from the list. If that backup fails, nothing is restored. To restore without it, for example over a damaged database, add `--no-backup`.

In the web UI, Configuration, then Extensions, has **Back up** and **Restore…** in the menu of an extension with data. **Restore…** lists only the archives in `/var/backups/abox/ID/`. A whole-box backup and restore are commands only.

## Export the configuration

```sh
abox export
abox export --dir DIR
```

This writes the non-secret configuration and a sanitized manifest to `abox-export.json` in a folder on the box. On a terminal, `abox export` with no `--dir` asks for the folder. Give an absolute path. The default is `/var/backups/abox`. With no terminal, `--dir` is required. The command prints `✓ config.json checked, the manifest's secrets left out`, then `Exported to` and the file's path.

**Next:** [Read the doctor](/docs/how-to/doctor/)
