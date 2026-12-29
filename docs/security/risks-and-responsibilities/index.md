---
title: Risks and responsibilities
description: "What abox does not protect against, the common pitfalls, and what is up to you and to extension authors."
sidebar:
  order: 4
---

## What abox does not protect against

- **An extension you consent to.** An outside extension is root code you chose to run. abox does not judge the code. It shows you what the code can do and binds it to what you approved. Consent is a decision, not a check.
- **Prompt injection.** Text in issues, comments and repository files can steer the agents. On the box, the agents reach the code of every configured repository and its plain values. A repository's secrets reach them only as placeholders, but they can use each secret on its hosts. An injected prompt can make them call that service with your key, so give test or sandbox keys. They can also read the provider keys from the harness's process (Claude or OpenCode), which runs as their own account.
- **Your own sessions.** They run as your account, which can push through the git gateway to any branch but the default one. It can force-push and delete those branches. A prompt injected into a repository can steer a session, and not every action asks first ([Your own sessions](/docs/security/how-abox-protects-you/#your-own-sessions)). abox does not test or scan what you push from a session, and a session has no cost limit. Read what you approve.
- **What your CI does with a branch.** A changed CI file waits for a person. A changed test or build script does not, and your CI may run it as soon as abox pushes the branch ([Keep strong secrets away from branch builds](/docs/security/what-you-should-do/#keep-strong-secrets-away-from-branch-builds)).
- **Code you merge without review.** The agents never merge, and the agents can change the tests.
- **A compromised admin account or laptop.** Whoever controls them controls the box.
- **The Compose check is a filter, not a sandbox.** It reads the settings an extension declares. A script that a command runs can still name another project or publish a port, and Docker access is root-equivalent. It is not an image scan.
- **Costs the harness does not report.** The limits rest on what the harness reports: the costs of the OpenCode server, or the estimates of the Claude Agent SDK. A run the harness cannot price, such as Claude on your sign-in, is not limited by the caps.
- **A Claude sign-in is the agents' own file.** With Claude on your Claude subscription, Claude Code keeps its sign-in in the agents' home, and the agents run as that account. The managed policy does not let Claude Code's file tools read it, but a command the agents run can still reach it. That is why a box on a sign-in should take work only from people you trust with your subscription: abox starts work for anyone on the people list that applies to the repository ([Third-party software and terms](/docs/security/third-party/)).

## Pitfalls

- An App installed on all repositories ([The GitHub App or a token](/docs/installation/github-app-or-token/)).
- `NOPASSWD: ALL` in sudoers ([What you should do](/docs/security/what-you-should-do/)).
- A token typed on a command line, kept in your shell history.
- A personal access token instead of the App: agentd then holds the long-lived token for every git operation.
- Limits set high, or to `0` (off).
- A box shared with other work or users.
- Doctor warnings left unread ([Read the doctor](/docs/how-to/doctor/)).
- A backup never copied off the box, or never restored ([Back up and restore](/docs/how-to/backup-and-restore/)).

## Your responsibility as a box admin

- What you install, and what you merge.
- Who is on the box's people list and on each project's list: they direct the agents.
- The box's operating system updates and its SSH access.

## Your responsibility as an extension author

- Ask for the least: declare only the capabilities, services and credentials the extension needs. A service gets only the credentials its manifest lists, and abox's own extensions follow the same rules.
- Print no secret to a log or standard output.
- Pin your sources and images.
- Write an honest manifest: it is what the admin consents to.
- Let only the service that needs a credential read it.

See [Secrets](/docs/guide/secrets/), [Services](/docs/guide/services/) and [The manifest](/docs/reference/manifest/).

## Report a problem

If a secret shows up in a log, a file, a transcript or a commit, treat it as leaked. Rotate it at the provider first, then remove the copy. Never paste the value into an issue.
