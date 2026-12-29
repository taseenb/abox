---
title: Add and sync skills
description: "Give every agent on the box your own skills: add one from a folder or a git repository, list, remove, and keep a local folder in sync with the box."
sidebar:
  order: 9
---

A skill is a folder with a `SKILL.md` that tells the agents when and how to do one thing. The box keeps all of its skills in one place, whichever harness runs the agents. You add yours with `abox skills`.

abox puts no skill on a box. A box starts with none. The store holds what you add and what an extension brings. abox has two skills of its own, `abox` and `abox-extension-developer`. They are for your own coding agent and for `abox ask`, never for the box's agents ([Export abox's own skills](#export-aboxs-own-skills)).

With Claude, a repository's own skills also reach the runs on that repository. They are the skills in its `.claude/skills/` folder, or in `.agents/skills/` when it has no `.claude/skills/`. Read the skills in a repository before you let agents run on it.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)). Adding from a git URL needs `git` on the machine you run the command from.

## The store

The store is `/var/lib/abox/skills/store/`, in root's state and outside the agents' home. It belongs to root: every folder is `0755` and every file `0644`, so the agents can read it and never write it.

The agents see the store at `.agents/skills/` in their home (`AGENT_HOME`, `/home/abox-agent` on a default box). There, that folder is an empty mount point that belongs to root. The services that run as the agents, the harness and the workspace helper, mount the store on it read-only. A run reads the store whatever the agents do in their home. The mount is optional (`BindReadOnlyPaths=-`), so a missing store does not stop those services. The doctor's `skills store` check then fails and tells you to run `sudo abox config sync`.

Beside the store, root keeps `/var/lib/abox/skills/manifest.json`. For each skill, it lists the sha256 of each file, the skill's owner and its source. The owner is `admin` (you) or `ext:ID` (an extension). abox uses the manifest to tell what it wrote from what someone changed by hand.

The managed OpenCode configuration lists that path, so OpenCode's agents find every skill in it. Claude's agents find it through `~/.claude/skills`, which is a link that belongs to root. Suppose `~/.claude/skills` is a real folder of skills (Claude Code's own) when abox makes the link. Then abox first copies it to `/var/backups/abox/skills-STAMP/harness-skills/` and says so, and it never deletes the folder unseen.

Every command below is in the [`abox skills` reference](/docs/reference/cli/skills/).

## What a skill must be

A skill is valid when:

- it is a folder whose name is lowercase letters, digits and dashes, with a letter or digit first, and 64 characters at most;
- it holds a `SKILL.md` whose front matter (between two `---` lines, plain `key: value` lines) has `name`, equal to the folder's name, and a `description` of 1024 characters at most, which the agents read to choose the skill;
- it has 200 files at most and 1 MiB in all;
- every file is a plain file inside the folder: no symbolic link, no hard link, and no `..`.

When abox reads a folder, it leaves out every file and folder whose name starts with a dot, such as `.git`, `.env` and `.DS_Store`. It accepts an executable file, but the store writes every file `0644`, so a script loses its executable bit.

Your laptop checks each skill before it sends it, and root checks it again on the box. One skill that fails stops the whole command, and nothing changes. Keep keys out of skills: every agent reads them, and abox does not scan your skills for credentials.

## Add a skill

```sh
abox skills add ./review-checklist
abox skills add ~/skills
abox skills add https://github.com/OWNER/REPO
abox skills add https://github.com/OWNER/REPO#path/to/skills
```

`PATH` is one skill's folder, or a folder of skills (each folder in it that holds a `SKILL.md`). abox clones a git URL on your laptop with `--depth 1`, into `~/.abox/cache/skills/`, and removes the clone afterwards. The box never fetches a skill. A git URL has a scheme, such as `https://` or `ssh://`. abox reads anything else as a folder, including `git@github.com:OWNER/REPO`. When you run the command on the box itself, root clones into its own temp folder. `#SUBDIR` selects that folder of the repository. The clone asks nothing and reads none of your git configuration. abox refuses a URL that holds a password, or a user that is not an `ssh://` URL's. For a private repository, clone it yourself and add its folder.

On a terminal, `abox skills add` with no path asks for it (a folder, a folder of skills, or a git URL). Without a terminal, a missing path is a usage error.

abox prints one line for each step: reading the folder or cloning the URL, then adding the skills to the box. `-v` also shows how many files each skill has and where it came from.

If you added a skill of the same name before, the new one replaces it, and abox keeps the old copy in `/var/backups/abox/skills-STAMP/` (STAMP is the UTC time). abox refuses a name that an extension owns, and it names the extension.

A skill is text that your agents follow, like a prompt. Read a skill from somebody else before you add it.

An answer from `abox ask` can also propose a skill ([Ask abox a question](/docs/how-to/ask/)). abox shows you the change first and adds the skill as yours only when you accept it. On the command line you choose **Apply**. In the web UI you open **Review** and choose **Save**. The skill's source is `abox ask`.

## List and remove

```sh
abox skills list
abox skills remove review-checklist
```

`list` prints a table with one row for each skill:

| Column | Meaning |
|---|---|
| `NAME` | the skill's folder |
| `OWNER` | `admin` (yours) or `ext:ID` (an extension's) |
| `SYNC` | `in sync`, `changed here`, `changed on the box`, `changed on both`, `owned` for an extension's skill, or `no folder on the box` for a skill the manifest lists whose files are not on the disk |
| `SOURCE` | where it came from: the folder's absolute path, `URL#SUBDIR@COMMIT` for a git URL, `extension ID`, `abox ask`, or `local` for what a sync sent |

`SOURCE` is the last column, and abox cuts it to fit your terminal. A commit shows its first 12 digits, and `list --json` keeps the whole source.

Sometimes the manifest lists a skill whose folder is not on the box. That skill shows `no folder on the box`. `abox status` names it too, with the command that clears it:

```text
! Skill review-checklist is listed but missing on the box. Run abox skills remove review-checklist to remove it
```

`remove` drops that record. There is nothing on the disk to back up or delete.

`SYNC` compares the box, your local folder `~/.abox/skills/` and the last sync. A skill you added from another folder shows `changed on the box` until a sync brings it to `~/.abox/skills/`. A skill that is only in your folder shows `(here only)` as its source.

`remove` deletes one of your skills from the store, after it keeps a copy in `/var/backups/abox/skills-STAMP/`. abox refuses to remove an extension's skill, and it names the extension. On a terminal, `abox skills remove` with no name offers your skills, each with its description, and never an extension's skill. Without a terminal, a missing name is a usage error.

## Keep a folder in sync

`abox skills sync` makes `~/.abox/skills/` on your laptop and the box's skills the same, in both directions. This way you can edit skills with your usual tools and keep them in git.

```sh
abox skills sync
abox -b BOX2 skills sync ~/work/skills
abox skills sync --prefer local
abox skills sync --yes
```

`DIR` defaults to `~/.abox/skills/`. Always use the same folder for one box. abox keeps one record of the last sync for each box, not for each folder. If you sync another folder, abox takes each skill that is missing there as removed, and removes it from the box. abox refuses a folder that does not exist, such as a mistyped path. On a terminal, the list shows these files as `(removed)` before you answer. `--yes` does not ask. The folder's layout is `NAME/SKILL.md` and the skill's other files. Only your skills take part. A sync leaves an extension's skills out, and it refuses a local skill with an extension's name.

abox keeps what both sides held at the last sync, in `~/.abox/state/BOX/skills.json`, and decides each file against that record:

| This file, since the last sync | What a sync does |
|---|---|
| the same on both sides, or changed the same way on both | nothing |
| changed or removed here only | sends it to the box |
| changed or removed on the box only | brings it here |
| changed on both sides, differently | a conflict |

A removal is a change like any other. If you remove a skill from your folder, a sync removes it from the box. If a skill is gone from the box, a sync removes it from your folder, after a backup. This also happens on a new machine, after its system was reinstalled, or after an uninstall with `--purge-data`. A plain uninstall keeps the skills, and the next install uses them. There, first add your skills again with `abox skills add ~/.abox/skills`, and only then sync. A [restore](/docs/how-to/backup-and-restore/) brings back the skills that the archive holds.

Before the first sync there is no record. So a file that is only on one side goes to the other, and a file that differs between the sides is a conflict. A sync after you deleted the whole `~/.abox/skills/` folder is a first sync again: the box's skills come back.

**Conflicts.** On a terminal, abox asks about each conflicting file: keep local or keep the box's. Answer `s` to skip, and the whole sync is cancelled: abox prints `nothing was synced`, exits 1 and changes nothing. An answer that is none of these asks the question again; after three questions in all, the sync is cancelled. Ctrl-D cancels it too, and Ctrl-C exits 130. `--prefer local` or `--prefer box` settles every conflict that way and asks nothing. With no terminal and no `--prefer`, the sync refuses as a whole and changes nothing.

**Asking before it changes anything.** On a terminal, abox lists the files it will send and bring, and it asks `Sync these changes? [y/N]`. `--yes` asks nothing, conflicts included. Give it `--prefer local` or `--prefer box`, or a conflict refuses the whole sync. With `--yes`, the list of files goes to the details (`-v` shows it). With no terminal and no `--yes`, abox changes nothing, says so, and exits 1. abox does not remember a refusal, so the next sync plans again.

**What it prints.** It prints one line for the box's change (`Sent review-checklist to prod`). Then it prints a summary such as `skills: sent 3 files to prod and brought 1 to` and the path of your folder. When both sides already match, it says they are in sync.

**Backups.** abox first keeps what a sync replaces or removes. On your laptop, the backup is in `~/.abox/backups/skills-STAMP/`. On the box, it is in `/var/backups/abox/skills-STAMP/`, which only root can read.

If a skill in your folder is not valid, the sync stops with the reason and changes nothing.

On the box itself, run these commands with `sudo`. The local folder is then the admin's `~/.abox/skills/`.

`abox config sync` does the same for your configuration, prompts and admin files: see [Edit and sync the configuration](/docs/how-to/configuration/). `abox status` prints one line when either sync is owed.

## Export abox's own skills

```sh
abox skills export
abox skills export abox-extension-developer --dir ~/.claude/skills
abox skills export --force
```

abox has two skills of its own: `abox` (what abox is and which command does what) and `abox-extension-developer` (how to write an extension). `abox skills export` writes them as `DIR/NAME/` for the coding agent you use yourself, and it writes both when you name none. `DIR` is the folder your agent reads skills from, and it is `.agents/skills` in the current folder by default. abox replaces a folder that another abox version wrote only with `--force`. It never replaces a folder that abox did not write, so move that folder away first.

The command runs on the machine you are on and touches no box. It is not `abox skills add`, so the box's agents do not get these skills. The skills match your client's version. After `abox update`, run `abox skills export --force` again. `abox ask` reads the same two skills ([Ask abox a question](/docs/how-to/ask/)).

## Skills that come with an extension

An extension can carry skills, each in `skills/NAME/SKILL.md` in its folder. `abox ext add` puts them in the store as `ext:ID`'s skills, and `abox ext remove` removes them. You cannot change them. `abox skills remove` and `abox skills sync` leave them alone and name the extension.

If one of your skills has the same name as one of the extension's skills, abox refuses to add the extension and names your skill. Remove or rename yours first.

## In the web UI

Configuration has a **Skills** tab. It is read-only. It lists each skill with its description, its owner (yours, or the extension's), its source, and `in sync` or `changed on the box`. Here `in sync` means the box holds what abox wrote. A skill edited by hand under the store, or a folder that abox did not write, shows `changed on the box`. Add, remove and sync from a terminal. See [Open the web UI](/docs/how-to/web-ui/).

**Next:** [Edit and sync the configuration](/docs/how-to/configuration/)
