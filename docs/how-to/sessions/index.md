---
title: Work in direct mode
description: "Direct mode (aka vibe coding): open a session with abox claude or abox opencode in a project or a repository, drive the harness yourself, continue a conversation, and push the work."
sidebar:
  order: 2.3
---

In direct mode (aka vibe coding), you drive the harness yourself. `abox claude` or `abox opencode` opens a **session**: the harness, in a project or a repository on the box, in your terminal. It suits work that you want to shape as you go. For work that you can describe and leave, use autonomous mode: [start a task](/docs/how-to/run-an-agent/) on GitHub. You can use both at once.

abox runs no tests, scan or review on a session's work, and a session has no cost limit. You check the work, and `abox push --pr` opens a draft pull request with it.

The harness runs on the box as the person's account, which holds no GitHub credential. A repository has one working copy in `~abox-dev/work`. A repository that is in no project has the folder `OWNER__REPO`, such as `~/work/acme__web`. A project has the folder `project.NAME`. It holds a `scratch/` folder and one folder for each member. A member's folder is named after the repository, such as `web`. It is named `OWNER__REPO` when two members share a name.

The harness reads abox's instructions for a session: it has no sudo, no `gh` and no GitHub credential, and it pushes with `abox push`.

In a repository's folder, its shell commands get the repository's values from `abox secret set`. A secret is a placeholder there, and the box's proxy puts the real value into requests to the secret's hosts ([Give a repository a secret](/docs/how-to/secrets/)).

The two harnesses differ in what they ask before they act:

- **Claude** starts in Claude Code's default permission mode. It asks before it edits or writes a file, and before a shell command, except the commands that Claude Code itself counts as read-only. You can change the permission mode inside the session, but abox does not allow the one that skips every question. An "always allow" answer does not last, and a repository's own settings cannot allow more.
- **OpenCode** asks, in its `build` and `plan` agents, before a command line that pushes, or that names a git remote or the git configuration. Your own agents do not ask. Its other edits and commands follow OpenCode's own defaults. A script that the agent writes and then runs is not caught.

See [Your own sessions](/docs/security/how-abox-protects-you/#your-own-sessions).

**Prerequisites:** an installed box ([Install a box](/docs/installation/install-a-box/)), and the harness installed with a model (the installer's, or one added with `sudo abox ext add claude-code --model anthropic/MODEL`, [Harnesses](/docs/how-to/harnesses/)).

## Open a session

```bash
abox opencode acme/web
```

With Claude, the command is `abox claude acme/web`. The session takes the terminal until you close it.

If you name a repository that is a member of a project, the command opens the project's session and starts in that member's folder. For example, if `acme/web` is in the project `shop`, `abox claude acme/web` starts in `~/work/project.shop/web`.

Without a repository or a project, a picker lists the projects first, then the repositories that are in no project. Each row shows the folder's branch and its pending changes, or `reading…` for a moment. A folder that was never opened shows `not opened yet`. Type to filter, press Enter to open, and Esc to cancel. Type `acme/web` to find the project that holds it. The command needs a terminal.

The first open clones the repository through the git gateway and says `Cloning OWNER/REPO through the gateway (first open)…`. Press Ctrl-C to stop it. The half clone is removed, and the next open clones again. The command asks for the sudo password once. If the box cannot push to the repository, the first open says why, and the session opens anyway.

Your git name and email are checked on your computer before the command connects. When one is missing, the command names the `git config --global` command to run. The identity goes to the box once on standard input, and again only when it changes. It is never on a command line. For OpenCode, your own `~/.config/opencode/tui.json` goes to the box the same way. It must be valid JSON of 16 KiB at most. Otherwise abox warns you, and the session opens without it. abox looks for it in `$XDG_CONFIG_HOME` when that is set.

If a project's member has an older clone in `~/work/OWNER__REPO`, the next open moves it into the project's folder and says `moved ~/work/acme__web to ~/work/project.shop/web`. While a session is open, nothing moves. The command says so, and you close the session and run it again.

After you rename a project, the next open moves its folder to the new name in the same way. If both folders exist, nothing moves, and the command names where your earlier work is.

Claude uses the box's sealed Anthropic key. If the box has none, sign in once with `/login` inside the session. `abox claude login` signs in the agents, not your sessions: the two sign-ins are separate.

OpenCode's session talks to your own OpenCode server on the box. The first session starts it, and it stops an hour after your last session closed. The next session starts it again, which takes a few seconds.

## Continue a conversation

Every flag after the repository or the project goes to the harness as it is. Run the same command with `-c` to continue the last conversation. Do this after a dropped connection or a closed window too: both end the session on the box, and its conversation is kept.

```bash
abox opencode acme/web -c
```

When the session ends, the command prints its cost and then the command to continue. On a box signed in with `/login`, a Claude session prints the cost Claude Code saved, even on a subscription, which is not billed per use. The doctor shows it beside the runs' spend. A session is never capped.

## Open a port of the box

A program that you start in a session, such as a dev server, listens on the box. The ports of an extension, such as Memory's web UI, are on the box's loopback too. To open a port from your computer, make an SSH tunnel to it:

```bash
ssh -N -L 9999:127.0.0.1:9999 you@box
```

Then open `http://127.0.0.1:9999` on your computer. Ctrl-C closes the tunnel. The first number is the port on your computer, and the last one is the port on the box.

## Push the work

```bash
abox push acme/web -m "Fix the login page" --pr
```

`abox push` commits the folder's uncommitted work with the title. Work done on the default branch moves to a new branch, `abox/<slug of the title>`, first. abox picks another name if that one is taken. Your folder stays on the new branch, and the default branch goes back to the remote's. Without `-m`, `abox push` asks for a title when there is uncommitted work, and without a terminal it refuses. When all work is committed, it needs no title, and a new branch is named after the last commit's subject. abox refuses a folder that is on no branch (a detached HEAD).

`abox push acme/web` pushes that repository only, even when it is in a project. `abox push shop` pushes every member of the project `shop`. Inside a session you can leave the name out. In a member's folder, `abox push` then pushes that member only. In the project's own folder, it pushes the whole project. From your laptop without a name, it pushes the only project or repository, or asks which one on a terminal. Without a terminal, it names the command to run.

`abox push` then pushes each repository's folder through the git gateway. With `--pr`, it opens a draft pull request for each pushed repository. The gateway never accepts a push to a default branch or a tag. It lets you delete or force-push any other branch, the agents' `agent/` branches too.

`abox push` checks first that the box can push every member with work. When one member fails this check, it commits and pushes nothing, and it names each member's reason and fix. After the check, it pushes each member on its own. If GitHub refuses one push, for example because the branch moved there, the others stay pushed. `abox push` also runs inside the session. A refused push or draft pull request exits 1.

Put throwaway files in a project's `scratch/` folder. The box removes the files there that did not change for 7 days.

**Next:** [Choose a model and limits](/docs/how-to/models-and-limits/)
