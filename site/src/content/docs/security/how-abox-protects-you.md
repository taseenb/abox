---
title: How abox protects you
description: "The secrets proxy, accounts, sealed credentials, sandboxes, consent and review gates that stand between the agents and your credentials."
sidebar:
  order: 2
---

abox does not ask you to trust the model. It limits what the agents can reach.

## The secrets proxy

The code that your agents build often needs a key to an outside service, such as a payment API. With the secrets proxy, the agents call that service without ever seeing the key. It works in both modes: for a run's commands, and for the commands of your own sessions.

1. The request leaves the run with a placeholder.

   ![The builder's request leaves the code. The place for the secret in it is empty.](/docs/art/secret-ask-light.svg)

2. The proxy, on the same computer, puts the value in.

   ![The request is in the secrets proxy, at the end of the lane, where the secret joins it.](/docs/art/secret-added-light.svg)

3. The host answers.

   ![The request is at the service, with the secret on it.](/docs/art/secret-answer-light.svg)

4. The answer comes back with clean headers.

   ![The answer comes back to the builder with no secret. The proxy keeps it.](/docs/art/secret-clean-light.svg)

What it does:

- The secret is sealed on the box. Commands get a placeholder instead of the value.
- The proxy puts the value into the headers of requests to the hosts you choose for that secret, and to no other hosts.
- To do this, the proxy decrypts the HTTPS to those hosts with the box's own certificate authority.

Keep in mind:

- The agents can still use the secret on those hosts, so give test or sandbox keys.
- A secret belongs to a repository, but that is not a wall: a run on another repository, or a session, that finds the placeholder can use it too. Give public repositories a box of their own.
- A plain value is not a secret: the agents can read it.
- The proxy is for your project's secrets, not for the model providers' keys. The harness needs those, and the agents can read them from its process ([Risks and responsibilities](/docs/security/risks-and-responsibilities/)).

To add a secret, see [Give a repository secrets](/docs/how-to/secrets/).

## Separate accounts

- The agents run as their own account, `abox-agent`. The agents include the harness (Claude or OpenCode) and every tool the agents run. The daemon, agentd, runs as the service account `abox`.
- The agents' account holds no GitHub credential and cannot open the sockets where the GitHub extension answers.
- The `github` extension's own service holds the GitHub credential, which is a token or the App's key. abox seals it for that extension only. agentd keeps in memory the git tokens that the extension gives it, to remove them from what it publishes: an App's token until an hour after it expires, and a personal access token for as long as agentd runs.
- abox's command line (the doctor, the repository wizard and `abox auth`) only reads GitHub, through that extension.
- agentd asks the extension for a git credential for each git operation. It also opens draft pull requests and posts replies through the extension.
- Only agentd and the git gateway, which both run as `abox`, can ask the extension for a git credential. The socket belongs to root and the group `abox-repo-host-1`, with mode `0660`. Neither the agents' account nor your account is in that group.
- The web UI runs as a third account, `abox-web`, which holds no credential. Every change it makes goes to a root helper. The helper answers only the web UI's service and runs one operation from a fixed list, with no shell. A sensitive change needs a login from the last 10 minutes. Sensitive changes include those to a credential or a repository's secrets, a repository or a project, the configuration, the people list, the run prompts, the skills and the harness files. Adding, updating or purging an extension is sensitive too.
- The web UI listens only on the box's loopback address, so you reach it through an SSH tunnel. You log in with a one-time link that `abox web` makes as root. The link works once, within 5 minutes, and opens a session of 8 hours. After five failed logins within a minute, the web UI refuses logins for a short time.

See [The GitHub App or a token](/docs/installation/github-app-or-token/) and [Open the web UI](/docs/how-to/web-ui/).

### Your own sessions

The box has a fourth account, `abox-dev`, which is yours. In direct mode, `abox claude` and `abox opencode` open [sessions](/docs/how-to/sessions/) that run as it.

- A session runs in a sandbox that hides the agents' home and your admin account's home.
- A Claude session starts in Claude Code's default permission mode. It asks before it edits or writes a file, and before a shell command, except the commands that Claude Code itself counts as read-only. You can change the permission mode inside the session, for example to accept edits without asking, but abox does not allow the one that skips every question.
- In an OpenCode session, the `build` and `plan` agents ask before a command line that pushes, or that names a git remote or the git configuration. Your own agents from `~/.abox/opencode/` do not ask. Other actions follow OpenCode's own defaults. A script that the agent writes and then runs is not caught.
- Your account holds no GitHub credential. Its git goes through the git gateway, which serves only your account and only the configured repositories.
- A session uses the box's sealed provider keys, and abox gives them to the harness's process, which runs as your account. A program that the session runs can reach them, as with the agents.
- The gateway refuses tags and the default branch. It allows a force-push and a branch deletion on every other branch, including the agents' pull request branches. The default branch is GitHub's, not the `--base` of the repository on the box. If you work on another base branch, protect it with a branch rule on GitHub.
- The gateway writes one line for each push, draft pull request and access check to `/var/log/abox-gateway/gateway.jsonl` on the box. `abox audit` does not show these lines.

## Sealed credentials

- Credentials are sealed (encrypted) with `systemd-creds`. The key that opens them is in the box's TPM2 chip when systemd can use one. Otherwise it is the host's key, a file on the box's disk that only root can read. That file is not encrypted, so a copy of the whole disk holds the credentials and the key that opens them. Many VMs have no TPM2: [encrypt the box's disk](/docs/security/what-you-should-do/#encrypt-the-disk-of-a-box-without-tpm2).
- A service reads only the credentials its unit loads, through `$CREDENTIALS_DIRECTORY`. The variable is removed from the programs it starts.
- You supply some credentials: the GitHub token or App key and the provider keys. abox generates others and never asks you for them: the OpenCode server's password, Memory's database password (when you add `hindsight`), the git gateway's secret, the key of the secrets proxy's certificate authority, the password of your own OpenCode server, and any credential that an extension's manifest marks `generate`.
- Claude has no generated credential. It uses a sealed Anthropic key or your own Claude sign-in. abox reads only the date that sign-in ends, and keeps, shows and sends no token of it (see [Third-party software and terms](/docs/security/third-party/)).
- A secret value is never on a command line or in a log.
- abox itself writes two secrets in plain text. The git gateway's secret is in your account's `~/.git-credentials` (mode `0600`), and it only lets your account use the gateway. The password of your own OpenCode server is in a file under `/run` that only root can read, and a reboot removes it. The other credentials that abox stores in files are sealed.
- Memory's containers get their secrets as environment variables, which Docker keeps in its own files that only root can read.

### GitHub tokens and keys

- An App's installation token is narrowed to one repository and one kind of use: the API, git or reading. The one exception stays in the extension: a token that can only list the installation's repositories. An installation token lives about an hour. The extension keeps it in memory and renews it when less than five minutes are left.
- For a git operation, agentd or the git gateway receives the repository's git token. With a personal access token, that is the token itself. Neither writes it to a file or passes it to the agents.
- When you create the App from the web UI (**Create GitHub App**), its private key goes from GitHub straight to the box. It never reaches your browser.
- When you upload an existing key (`.pem`) in the web UI, it passes through your browser and the web server, on its way to be tested and sealed. To keep it off the browser, run `abox github setup`, or `abox github app --app-id N --key KEY.pem`.

## Redaction

agentd removes the git token, the provider keys and the repositories' plain values from logs, the ledger, run trails, comments and pull request text. It finds them by their exact values, when they have 8 characters or more.

It also removes what its secret scan recognizes: GitHub tokens (`ghs_`, `ghp_`, `gho_`, `ghu_`, `ghr_`), private key blocks and the key shapes of many other services.

The web UI shows the trails, which are already redacted.

## Sandboxed services, one set of rules

- abox writes every extension's systemd unit itself, from the extension's manifest. No unit text from an extension reaches systemd.
- abox's own extensions and extensions from outside follow the same rules.
- agentd and the harness's service (Claude or OpenCode) run with `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome=read-only`, `PrivateTmp` and no capabilities.
- An extension's data hooks and checks run in a short-lived sandbox. The sandbox has no network, no other extension's data and none of abox's state, and it lasts 30 minutes at most.
- With two harnesses on a box, paths, mounts and groups keep them apart. One harness's units, and your sessions of it, cannot read the other harness's credentials, own folders or processes.
- A repository's setup and test commands cannot read either harness's credentials or own folders.
- Both harnesses still run as one account, so this is not an account boundary. They share the workspace and the rest of the agents' home, and one can leave code there that the other runs.

### Extension pages

- An extension's page runs in a sandbox with no cookie and no network. The page asks the box only for the operations its manifest lists.
- A page can ask for abox's reads and its own extension's operations. It can never ask for another extension's operations.
- A page cannot ask for one of abox's writes, with two exceptions for the pages of abox's own harnesses.
- The OpenCode page asks for abox's `harness.files_*` operations, which edit your admin files for the harness (your own OpenCode agents, commands and plugins).
- The Claude page asks for `provider.login`, for Anthropic alone, which seals your API key.
- These writes need a login from the last 10 minutes, and the extension's consent lists them.

### The local network

- The web UI, the harnesses, Memory and an extension's Compose ports are on the box's loopback. No setting puts them on the local network. A Compose port on any other address is refused.
- To open one of these ports from your computer, use [an SSH tunnel](/docs/how-to/sessions/#open-a-port-of-the-box).
- A container port that the agents publish without an address is on the box's loopback too.
- Memory has no password. Any program on the box can read, change and delete what the agents remember.
- An extension's service with network access can still listen on every address by itself. The local network's private addresses do not reach it, because its sandbox drops what comes from them. On a box with a public address, the internet can reach it.
- A program that the agents or your sessions run can listen on every address too. No machine of the local network can open a connection to it, because abox's firewall closes its answers. On a box with a public address, the internet can.
- An extension's service can reach public IPv6 addresses, which the other machines of a network often have. It can also reach the box's name server on every port when that server has a private address, such as your router's.
- abox restricts its own accounts only. Use a firewall of your own for the machine's other software.

### The firewall

abox loads a small nftables table of its own at boot. It does not change your own firewall rules.

- An extension's containers reach the internet and their own project. They cannot start a connection to the box or to the local network.
- The agents, your sessions and abox's own service account reach the internet and the box itself, but not the local network. The agents' containers have the same limit. Name lookups (port 53) stay open to any address.
- The local network cannot use a program that the agents or your sessions run, even when the program listens on every address. The program's answers are closed, so no connection opens. A single UDP message can still arrive.
- No program of the agents or your sessions answers on ports 49390 to 49399, where the web UI opens on your computer. This matters when the box is a VM on your computer, because the VM's tool forwards the box's ports to it.
- The agents cannot connect to the private address of a container that you start yourself on Docker's default network.
- The box's local name service (`127.0.0.53`) answers name lookups only. A program that listens on all addresses does not answer there on another port.
- The table does not hold containers that an extension's program starts outside its Compose project, because Docker access is root-equivalent. It does not hold your admin account or the other software of the machine.
- The table closes private addresses only. On a network with IPv6, the other machines often have public addresses, and those stay open.
- When another tool flushes every nftables rule, the table is gone until abox loads it again. `abox doctor` then fails its `firewall` row, and `abox doctor --fix` loads the table.

## Declared capabilities, and what abox refuses

An extension declares what it needs in its manifest. abox reads it strictly and refuses an unknown key, a key given twice, or a key in another case.

Each extension gets a risk level, which is `low`, `elevated` or `root-equivalent`. The consent lists the reasons. Docker access and an apt repository are `root-equivalent`.

Examples of what abox refuses:

- `abox ext add ID` for an id that no catalog holds (add an outside extension with `--from`);
- an outside extension that takes the id of one of abox's own;
- a file mode with the setuid, setgid or sticky bit;
- a service variable that systemd or the loader reads, such as `LD_PRELOAD`, `PATH` or `CREDENTIALS_DIRECTORY`;
- in a `compose.yaml`: `privileged`, `cap_add`, `devices`, the host's namespaces, a bind mount outside the extension's data folders, a port on an address other than loopback;
- in a `compose.yaml`: a log driver other than `json-file`, `local`, `journald` or `none`, and an image from a registry on the box or the local network. Docker itself makes these connections, so the firewall does not see them;
- in a `compose.yaml`: `include`, `extends`, `build`, `provider`, `models`, `use_api_socket`, a `security_opt` that can remove the confinement, another project's network or volume, a volume with `driver_opts` or a driver other than `local`, a secret, config or `env_file` read from outside the extension's data folders;
- a command that names another Compose project (`-p`, `--project-name`);
- in a skill's front matter: `permission`, `permissions`, `tools`, `allowed-tools` or `request`;
- an MCP server that is not a script in the extension's own folder, or that is named `abox`;
- an apt repository key that does not match its pinned SHA-256;
- a binary file in an outside extension's folder, except its icon (a PNG of 256 × 256 pixels). A binary that the extension needs comes as a download with a SHA-256.

See [The manifest](/docs/reference/manifest/).

## Consent at add time

- Adding an extension from outside (`abox ext add --from`) shows a consent screen before anything runs. The screen shows the risk level and its reasons, what runs as root, credentials, network and Docker access, every data hook in full, and the files. The default answer is no.
- Adding an official extension (`abox ext add ID`) shows the plan and asks `Apply these changes? [Y/n]`, where the default answer is yes. It shows no consent, because the extension is part of the abox release that you installed. Read its risk level first with `abox ext list`.
- You must type the id of a `root-equivalent` extension from outside. In a script, `--yes` also needs `--allow-root-equivalent`.
- With `--yes`, an outside extension also needs `--digest`, which is the tree's digest as `abox ext validate` prints it.
- The installed tree is bound to its digest. A tree that changed on disk is not used. A new version arrives only through `abox ext update`, or through `abox ext dev DIR` while you develop one. Both show what changes and ask again. `abox ext update ID --back` puts the previous tree back.

See [Add, remove and purge an extension](/docs/how-to/extensions/).

## sudo

- abox reads sudo's own listing of your rules (`sudo -n -ll`) to know whether a command needs your password. It runs no command of yours to find out.
- Your password goes to sudo only. The command abox runs never reads it. It reads only what comes after the password line.
- A secret you give from your laptop is read on your laptop and sent on standard input after that line, never as an argument of the ssh command.
- When you type a sudo password, a small process of yours keeps it in memory for 48 hours by default. The password is never written to a file, a command line or a log, and only your own user can ask for it. The process locks the memory that holds the password, so the system does not write it to swap. The process forgets the password at the time limit, at `abox lock` or at a reboot.
- Any program running as you can ask that process for the password, because sudo needs the password itself. Run `abox lock` when you leave the machine, or `abox remember 0` to remember nothing.
- For a command that uses the box's terminal, the password goes to the box through a pipe that lives for at most 10 seconds, never in a file or a command line.

See [The client on macOS and Linux](/docs/installation/client/#sudo).

## Spend limits

- `limits.max_cost_per_run_usd` (default 2) caps one run. `limits.max_cost_per_day_usd` (default 15) caps what all runs spend in a UTC day. A session has no limit.
- The costs are what the harness reports: those of the OpenCode server, or the estimates of the Claude Agent SDK. abox does not guess a price. A run the harness cannot price (Claude on your Claude sign-in, or a model with no price) is not limited by these caps.
- To bound such runs, set `limits.max_run_min`, the longest time a run may take. It is off by default.

See [Choose a model and limits](/docs/how-to/models-and-limits/).

## What `abox ask` sends

`abox ask` sends your question and a context to the model of the abox agent, through its provider. The context holds:

- abox's `abox` skill, and the extension developer's skill when the question is about extensions;
- facts about the box, which abox chooses one by one: the abox version, the harness and how it signs in, the model of each role, the extensions with their versions and states, the repositories' names, the limits, the units' states, the doctor's last warnings and failures (masked first), and whether agentd is paused;
- facts about your machine: the abox version, the system and the names of your boxes. When you ask in the web UI, the context says so instead and sends nothing about your browser.

It never sends a credential, a provider setting, an extension option, or a repository's commands or values. From your laptop the question goes to the box on standard input, never on a command line.

A value in your question that looks like a key (an `sk-` API key, a GitHub, GitLab or Slack token, an AWS or Google key, a private key block) is replaced with `[masked]` before the question leaves your machine or your browser, and again on the box. A password or a token of another shape is not caught.

The session that answers has no tool. Every action is denied, so nothing it says is run. It runs one turn in a private folder and keeps nothing, and Memory stays off for it. On Claude it also has no settings, no hook and no MCP server. On OpenCode it is a session of the ask's own server, whose configuration has no instructions, skills, plugins or MCP servers. Ctrl-C in the terminal cancels a question and ends its turn. In the web UI, Stop, Clear, signing out or closing the tab does the same. An answer can propose a change (an abox command or a skill). abox applies one only after you read its plan and say yes in the terminal, or press **Apply** in the web UI's Review, and its audit lines say `via: "ask"`. The audit trail records the model and the cost of each question, how many values were masked, and a cancel. It never records the question or the answer. The cost is not counted in the spend limits.

In the web UI the answer is shown without raw HTML: it is text, never run, and only a web address (`http` or `https`) becomes a link.

See [Ask abox a question](/docs/how-to/ask/).

## Review before delivery

These checks are for a run, in autonomous mode.

- Before a run's push, agentd exports the change, runs the repository's tests, scans the added lines for secrets, and opens a draft pull request. The pushed tree is the scanned tree.
- A change to a security-sensitive file, such as a GitHub workflow or `CODEOWNERS`, is not pushed until a person approves it. abox shows the files on the issue, on the box and in the web UI, and the pull request says who approved them ([Approve a security-sensitive change](/docs/how-to/control-a-task/#approve-a-security-sensitive-change)).
- Changes to dependencies, containers, and release and deploy scripts are listed near the top of the pull request.
- A reviewer agent reviews the change.
- The tests are a quality gate, not a security one: the agents can change them.
- The agents never merge. A person merges every pull request.

What you push from your own session goes through the git gateway, which checks only the branch or tag name. It refuses tags and the default branch. abox runs no tests, secret scan or review on it, and the gateway does not protect workflow files. GitHub refuses a change to a workflow file only when the box's credential lacks the permission for workflows.

**Next:** [What you should do](/docs/security/what-you-should-do/)
