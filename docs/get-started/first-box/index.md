---
title: A box in 10 minutes
description: "The shortest path from nothing to a first run or a first session: install the client, install a box, connect GitHub, add a repository, then start in autonomous mode or in direct mode."
sidebar:
  order: 2
---

This is the shortest happy path: install the client on your laptop, install a box from it, connect the box to GitHub, and add a repository. Then start in the mode you want: comment `/abox` on an issue for a first run, or open the harness yourself for a first session.

**Prerequisites:** a laptop on macOS or Linux (arm64 or amd64) with `ssh`; a computer or a VM with Ubuntu 24.04 or 26.04, or Debian 12 or 13, that you can SSH into as a user with sudo, not as root; an API key or a subscription for your models; and a GitHub repository you own. Claude takes an Anthropic API key or your own Claude subscription sign-in. OpenCode takes one key for each provider, including the key of a subscription plan, and no subscription sign-in ([Harnesses](/docs/how-to/harnesses/)).

## 1. Install the client

```sh
curl -fsSL https://github.com/taseenb/abox/releases/latest/download/install-client.sh | sh
abox self version
```

The script installs `abox` in `~/.local/bin` and needs no root. Before it installs, it checks the file's SHA-256 against the `SHA256SUMS` of the same release.

If your shell does not find `abox`, add the folder to your `PATH`: `export PATH="$HOME/.local/bin:$PATH"`, also in your shell's profile (`~/.zshrc` or `~/.bashrc`).

## 2. Install the box

Give your user on the box and the box's address, as you would to `ssh`. The user needs sudo and is not root:

```sh
abox install admin@box.example.com
```

The box gets the same release as your client. abox asks for the sudo password on your laptop and hands it to sudo on the box ([the client](/docs/installation/client/#sudo)). You type the model keys on the box's own terminal through `ssh -t`, so the abox client never sees them. The install prints one line per step. With `-v` it prints the installer's whole log, and the box's install log always holds that log too ([What it prints](/docs/installation/install-a-box/#what-it-prints)).

The installer asks you for:

- which harnesses the box runs: Claude, OpenCode or both (`Which harnesses should the box run?`), and with both, which one a run uses when its `/abox` line names none;
- the default model, as `provider/model`;
- an optional small model;
- each provider's API key (hidden input; with your own Claude subscription, press Enter to skip the Anthropic key, and sign in at [step 5](#5-check-the-box-and-start-it));
- `Enable Memory (long-term memory for the agents, about 2 GB)? [y/N]`.

The Memory question is skipped when you gave `--ext`, or when no model key was entered.

The installer adds the harnesses you chose and the `github` extension. It asks for no consent: it writes what each one may do to the install log, and prints it only with `-v`. At the end, it registers the box on your laptop under the first label of its host name (here `box`), or under `--name NAME`. `abox list` shows your boxes.

To answer the harness question on the command line, add `--harness claude-code`, `--harness opencode` or both, such as `--harness claude-code,opencode` (runs that name no harness use the first). Change the models later with `abox model`, which shows a picker on a terminal.

## 3. Connect GitHub

By default the box uses its own GitHub App. The install offers to connect it; if you said no, or want to do it again, run the github extension's setup:

```sh
abox github setup
```

Choose **A new GitHub App**. The terminal asks who owns the repositories, then opens the box's web page in your browser. Press Continue, make the App on GitHub's page and install it on your repositories. GitHub sends the key to the box, and you press Enter in the terminal. At the end, the setup offers to add you to the people list ([step 6](#6-run-an-agent)). To use a token instead, see [The GitHub App or a token](/docs/installation/github-app-or-token/).

## 4. Add a repository

At the end of the install, on a terminal and once GitHub is connected, the installer asks `Add a repository? [Y/n]` and runs the repository wizard. You can also run the wizard later:

```sh
abox repos add
```

For more, see [Add a repository](/docs/how-to/add-a-repository/).

## 5. Check the box and start it

```sh
abox status
abox doctor
abox standby off
```

If the runs use your own Claude subscription in place of a key, sign in first: `abox claude login`. It shows an address to open in your browser ([Harnesses](/docs/how-to/harnesses/#with-your-own-claude-subscription)).

A new box is on standby: it reads nothing from GitHub and starts no run. When the doctor shows no failure, turn standby off with the last command.

The box is ready for both modes. Start with either one: a first run in autonomous mode ([step 6](#6-run-an-agent)), or a first session in direct mode ([step 7](#7-open-a-session)).

## 6. Run an agent

This is autonomous mode: you hand over an issue, and the harness you chose works on it with nobody at the keyboard.

Add yourself to the people list first, because only a listed person can start a run. If you said yes to the setup's question, you are on the list. If not, run `abox people add NAME github:YOUR_LOGIN`, where `NAME` is any name you choose and `YOUR_LOGIN` is your GitHub login. On a box that uses a token, give the login of the account you comment from: abox ignores the comments of the token's own account. A person who is not on the list gets a reply that ends with `is not on this box's people list. An admin can add you.`

Then open an issue in the repository. When a listed person opens an issue, abox replies once: `Comment /abox to start, or /abox plan to plan first.` You can turn this reply off for a repository with the `--new-thread-hint` option of `abox repos set`. Comment `/abox`. abox answers with an eyes reaction when it accepts the comment, and it labels the issue `agent:working`. It also posts a start comment, "Working on it.", with the commands to follow the run (`abox tasks` and `abox web`). The run ends with a draft pull request labelled `agent:review`. [Start a task](/docs/how-to/run-an-agent/) has the rest.

## 7. Open a session

This is direct mode: you drive the same harness yourself, in your terminal. Name your repository:

```sh
abox opencode OWNER/REPO
```

With Claude, the command is `abox claude OWNER/REPO`. The box must hold the harness that you open.

abox checks that git on your laptop has your name and email, and asks for the sudo password unless it remembers it. The first open clones the repository. Then you type, and the harness works on the box. If the box has no Anthropic key, sign Claude in with `/login` inside the session: the agents' sign-in in step 5 is not for your sessions.

When the work is ready, push it from your laptop and open a draft pull request:

```sh
abox push OWNER/REPO -m "Fix the login page" --pr
```

abox runs no tests, scan or review on this work, so check it yourself. To continue the conversation later, run the first command again with `-c` at its end. [Work in direct mode](/docs/how-to/sessions/) has the rest.

## How you reach the box

The box needs no inbound port for GitHub. The client reaches it over SSH. The web UI listens on the box's own `127.0.0.1`, and `abox web` reaches it through an SSH tunnel.

**Next:** [Concepts](/docs/get-started/concepts/)
