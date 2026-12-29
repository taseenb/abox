---
title: Third-party software and terms
description: "The third-party software abox installs or calls, where to read its terms, and how Claude uses Claude Code and your own Claude subscription within Anthropic's policy."
sidebar:
  order: 5
---

abox installs and calls software that other people own. Each one has terms or a licence of its own. They apply to you, because you are the user and you accept them. This page names the software and links to its terms. It also explains how abox uses Claude Code, where Anthropic's policy affects how you can sign in.

## What abox installs or calls

| Software | What abox does with it | Its terms |
|---|---|---|
| Claude Code and the Claude Agent SDK | A harness, Claude: pinned releases, checked against their integrity, run unmodified as the agents' account by the `claude-code` extension | [Anthropic's terms](#claude-claude-code-and-your-claude-subscription), below |
| OpenCode | A harness, OpenCode: a pinned release, checked against its integrity, run as the agents' account by the `opencode` extension | [opencode.ai](https://opencode.ai) |
| GitHub | The App or token that reads and writes your repositories, through the `github` extension | [GitHub Terms of Service](https://docs.github.com/en/site-policy/github-terms/github-terms-of-service) |
| Model providers | The provider you configure receives your prompts and your code, under your key | the provider's own terms, which you accepted when you opened the account |
| Docker | The `docker` extension installs Docker's packages from Docker's own apt repository | [Docker's legal pages](https://www.docker.com/legal/) |
| mise | The `mise` extension downloads a pinned release | [mise](https://mise.jdx.dev) |
| Hindsight, PostgreSQL and pgvector | The Memory extension runs abox's build of the Hindsight image and the pgvector image (PostgreSQL), each pinned by its digest | [Hindsight](https://github.com/vectorize-io/hindsight), [PostgreSQL's licence](https://www.postgresql.org/about/licence/), [pgvector](https://github.com/pgvector/pgvector) |
| Node.js | The runtime of agentd and of the extensions' services, carried in abox's tree | [Node.js's licence](https://github.com/nodejs/node/blob/main/LICENSE) |
| Ubuntu or Debian | The operating system of the box | [Ubuntu's legal pages](https://ubuntu.com/legal), [Debian's licences](https://www.debian.org/legal/licenses/) |
| Geist and Geist Mono | The typefaces of this documentation site and of the web UI, each served from the site or the box itself, never from another origin | The SIL Open Font License 1.1: [Geist's](/docs/licenses/OFL-geist.txt) and [Geist Mono's](/docs/licenses/OFL-geist-mono.txt) texts, shipped with this site, and with the web UI in its `THIRD_PARTY_LICENSES.txt` |
| The Go modules in the `abox` binary | They are built into the binary | [Their licences](/docs/licenses/abox-binary.txt) |
| Astro, Starlight, Expressive Code and Pagefind | They build this documentation site and its search | [Their licences](/docs/licenses/site.txt) |
| Marks and icons of GitHub, OpenCode, mise, Hindsight and Lucide | They name what abox works with, and draw its figures | [Their licences](/docs/licenses/art.txt) |

abox itself is under the [Apache License 2.0](/docs/licenses/abox.txt).

For what abox only installs or calls, abox does not copy these terms, and they change. The third party's current terms are the ones that apply.

## Claude, Claude Code and your Claude subscription

Claude is one of abox's two harnesses ([Harnesses](/docs/how-to/harnesses/)). It is a third-party integration of Claude Code. abox runs Anthropic's `claude` binary, unmodified and as Anthropic published it, through the Claude Agent SDK. The binary runs as the agents' account and under a managed policy of abox's own. Claude Code never updates itself on the box. abox pins the version and checks the download against its integrity.

### Which terms apply to you

Anthropic's page on [legal and compliance](https://code.claude.com/docs/en/legal-and-compliance) says that Claude Code is subject to Anthropic's [Commercial Terms of Service](https://www.anthropic.com/legal/commercial-terms) for Team, Enterprise and API users, to the [Consumer Terms of Service](https://www.anthropic.com/legal/consumer-terms) for Free, Pro, Max and Ultra users, and to the [Usage Policy](https://www.anthropic.com/legal/aup). The Claude Agent SDK is governed by the Commercial Terms.

### What Anthropic's policy says about signing in

On the [Agent SDK overview](https://code.claude.com/docs/en/agent-sdk/overview) Anthropic writes:

> Unless previously approved, Anthropic does not allow third party developers to offer claude.ai login or rate limits for their products, including agents built on the Claude Agent SDK.

On its [legal and compliance](https://code.claude.com/docs/en/legal-and-compliance) page it adds that developers "may not collect, store, or intermediate Claude.ai credentials or session tokens", and that sign-in to a Claude account "must complete through Anthropic's own flow". The same page says that this does not prevent "an end user from signing in to the unmodified Claude Code binary with their own Claude subscription, including where a platform hosts Claude Code".

### What abox does about it

abox does not offer a claude.ai login. It has no login page, no OAuth flow and no token handling of its own for a Claude account. Claude runs in one of two modes, one at a time:

- **An API key.** Your own Anthropic API key, sealed like any provider key (`abox provider login anthropic`). The Claude service and your own Claude sessions use it, and OpenCode does too if you give it an Anthropic model. agentd loads it only to remove it from what abox publishes. Anthropic bills it to you.
- **Your own sign-in.** `abox claude login` runs Claude Code's own sign-in, the unmodified `claude auth login`, on your terminal. It runs as the box's agents account, in a session of its own with no controlling terminal of yours, and without any of the agents' own Claude Code settings. Anthropic's own flow completes the sign-in: you open an address in your browser and enter a code, or you use any other method Claude Code offers.

When you sign in, Claude Code keeps its own credentials file in the agents' home (`~/.claude/.credentials.json`). **abox never copies, seals, logs, shows or relays that file.** It reads one field of it, the date the sign-in ends, so that `abox harness status` can show the date and the doctor can warn once it has passed. It keeps, shows and sends no token. The backup, the web UI and the doctor's output leave it out, and the managed policy does not let Claude Code's own file tools read or edit it. `abox claude status` prints Claude Code's own answer, with anything shaped like a key or a token masked. The web UI's Claude page shows the same masked answer. It never signs in: it shows `sudo abox claude login` and `sudo abox claude logout` for you to copy to your terminal. abox sets neither `CLAUDE_CODE_OAUTH_TOKEN` nor a token made by `claude setup-token`.

Your own sessions (`abox claude OWNER/REPO`) run Claude Code as your account on the box, not as the agents. With a sealed API key, they use that key. Otherwise, sign in with `/login` inside a session. This is Anthropic's own flow again, and Claude Code keeps that sign-in in your account's home, apart from the agents' sign-in.

### A subscription is not shared

A Claude subscription is the plan of one person. abox does not enforce that: on a sign-in, as on a key, agentd starts work for anyone on the people list that applies: the box's list, or a project's own list for that project's repositories. Keeping a box on your subscription to yourself is your choice to make. List only yourself on the box's list and on every project's list, or use an API key. A session on your subscription is for you alone.

### What is not allowed

abox cannot stop you from doing these things, and Anthropic's terms do not allow them:

- Letting other people use a box that runs on your subscription: teammates, the contributors of a public repository, or anyone else whose `/abox` comment would start work on your plan. Use an API key for a box that serves others.
- Taking the token out of `~/.claude/.credentials.json`, using a Claude subscription in any other product, or using it for anyone else.
- Running more than ordinary, individual usage. Anthropic writes that the advertised limits of the Pro, Max and Ultra plans "assume ordinary, individual usage of Claude Code and the Agent SDK". A box that works around the clock on many repositories can be more than that. If you are unsure, use an API key, and read your plan's terms.

### The name

Anthropic's branding guidelines for products built on the Claude Agent SDK allow "Claude Agent", and "Claude" in a list that is already about agents, and they do not permit "Claude Code" or "Claude Code Agent" as a product's name. abox shows this harness as **Claude**, the agents' harness, wherever abox shows a name, and its command word is `claude`. Its extension id, `claude-code`, and the `claude` binary are technical names. Where this page says Claude Code, it names the software abox runs, in plain text. Using the name does not mean that Anthropic built or endorses abox.

## Your responsibility

You comply with the terms of every third party above. abox is not responsible for a use outside them, including how you sign Claude in or whom you let start work. This page is not legal advice, and the third party's own current terms prevail over it. If you are unsure about a use, ask the third party. For Anthropic, ask its [sales team](https://www.anthropic.com/contact-sales).

See also [Risks and responsibilities](/docs/security/risks-and-responsibilities/).

**Next:** [Risks and responsibilities](/docs/security/risks-and-responsibilities/)
