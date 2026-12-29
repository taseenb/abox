---
title: What you should do
description: "The settings and habits that keep a box narrow: a least-privilege App, an encrypted disk, scoped sudo, limits, consent, backups and review."
sidebar:
  order: 3
---

abox narrows what the agents can reach. These steps narrow what is left.

## Install the GitHub App on chosen repositories

On GitHub, when you install the App, choose **Only select repositories** and pick the box's repositories. abox's App asks for these permissions: contents, issues, pull requests and metadata. It asks for workflows only if you allowed it, and even then a run's change to a workflow waits for a person.

The doctor fails an App that lacks a permission. It warns about an extra permission, a subscribed webhook, and repositories the App can reach beyond your configuration (row `installation reach`).

```sh
abox doctor
```

See [The GitHub App or a token](/docs/installation/github-app-or-token/).

## Encrypt the disk of a box without TPM2

abox encrypts the credentials it keeps. Without a TPM2 chip that systemd can use, the key that opens them is a file on the same disk. Someone with a stolen drive, a VM's image or a full snapshot then has both. The doctor's row `credential sealing` says which one your box uses: `key mode tpm2` or `key mode host`.

With `key mode host`, encrypt the whole disk:

- **Your own computer or VM:** choose disk encryption (LUKS) when you install Ubuntu or Debian. It protects the disk while the box is off. The box then asks for its passphrase each time it starts.
- **A cloud VM:** check how your provider encrypts disks and snapshots, and who can copy them.

Disk encryption does not protect a running box from someone who is root on it. Neither does TPM2.

## Scope passwordless sudo to abox

If you want extension operations to run without a password, allow only that command, not everything. The CLI on the box is `/usr/local/bin/abox`.

Edit the drop-in with `visudo`, which checks the syntax before it saves:

```sh
sudo visudo -f /etc/sudoers.d/abox
```

Use exactly this line, where `ADMIN` is your admin account:

```text
ADMIN ALL=(root) NOPASSWD: /usr/local/bin/abox ext op *
```

Then, from your laptop, `abox ext op github status` runs without asking. Other commands still ask for the password.

With this line, any program that runs as your admin account can run every extension's operations as root without a password. This includes operations that change a credential. Add it only for an admin account that runs nothing else.

Do not use `NOPASSWD: ALL`. With it, any command the admin account runs becomes root without a password.

On sudo-rs (Ubuntu 26.04's sudo), keep the `*` at the end. sudo-rs refuses a glob in the middle of the arguments as a syntax error.

## Set spend limits you can afford to lose

The defaults are 2 US dollars a run and 15 US dollars a UTC day. A value of `0` turns a limit off. The limits are for runs: a session has none, and it prints its cost when it ends.

```sh
abox config edit
```

Or edit `~/.abox/config.json` on your machine and run `abox config sync`. The keys are `limits.max_cost_per_run_usd` and `limits.max_cost_per_day_usd`.

See [Choose a model and limits](/docs/how-to/models-and-limits/).

## Read the consent before you add an extension

Look at the risk level and its reasons, the services and the accounts they run as, the credentials the extension loads, the network and Docker access, the data folders, and the data hooks in full.

Check a folder before you add it, and pin the digest it prints:

```sh
abox ext validate ./my-ext
abox ext add --from ./my-ext
abox ext add --from ./my-ext --yes --digest sha256:...
```

A git source added at a commit stays at that commit. A branch or a tag may move. A new version comes only through `abox ext update ID`, or through `abox ext dev DIR` while you develop an extension. Both show what changes first. `abox ext update ID --back` puts the previous tree back.

See [Add, remove and purge an extension](/docs/how-to/extensions/).

## Keep the box dedicated

This is advice, not a check abox makes. Run no other services, users or secrets on the box, because it is not a workstation. Give public repositories a box of their own.

## Keep a backup, and try a restore

```sh
abox backup
abox backup --out DIR
abox restore --dry-run
```

The archive goes into `/var/backups/abox`, which only root can read. abox keeps only the newest archive there and deletes the one before it. With `--out DIR`, nothing is deleted. The credentials in the archive stay sealed. Copy the archive off the box yourself. A sealed credential opens only on the box that sealed it. After a restore on another machine, give the GitHub credential, the provider keys and the repository secrets again, and sign Claude in again (`abox claude login`) if it ran on your subscription.

See [Back up and restore](/docs/how-to/backup-and-restore/).

## Read the doctor after every change

```sh
abox doctor
abox doctor --fix
```

`--fix` repairs drift in file ownership, units and configuration. It deletes no data.

See [Read the doctor](/docs/how-to/doctor/).

## Give secrets from a file, never on the command line

A secret typed as part of a command lands in your shell history and in the process list. Use a file or standard input. abox reads it on your laptop and sends it on standard input.

```sh
abox github token --token-file ./token.txt
abox ext op ID NAME --secret KEY=./value.txt
abox secret set OWNER/REPO STRIPE_SECRET_KEY
```

`token.txt` holds the token alone. `abox auth set github_token` is refused, because `abox github token` tests the token with GitHub first. The `abox secret set` command asks for the value without showing it as you type. To read standard input, use `-` in place of a path.

See [Give a repository secrets](/docs/how-to/secrets/).

## Keep strong secrets away from branch builds

Your code host can run CI on each branch that abox pushes, before anyone reviews it. abox holds back a change to a CI or ownership file until a person approves it. It does not hold back tests, build scripts or package scripts, and your CI runs those too. So an agent's change can reach every secret that your CI gives to a branch build.

- Give deployment and release secrets only to protected branches. On GitHub, use environments with required reviewers or a branch rule.
- Give the workflow's own token read access unless a job needs more.
- Read the files before you approve a [security-sensitive change](/docs/how-to/control-a-task/#approve-a-security-sensitive-change).

## Review every pull request

Read each pull request as you would a stranger's. The agents never merge. You do. The agents can change the tests, so a green check is not a review.

abox does not test, scan or review what you push from a session. Run the tests and read the diff yourself before you push.

**Next:** [Risks and responsibilities](/docs/security/risks-and-responsibilities/)
