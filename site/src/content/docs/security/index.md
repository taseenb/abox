---
title: Security
description: "How abox keeps the agents' work apart from your credentials, what you should do, and what abox does not cover."
sidebar:
  order: 1
---

A box runs work you cannot fully trust. In autonomous mode, agents write and run code from the text of issues and comments. In direct mode, a harness works in your session, on code that you may not have written. Next to that work are the parts that must stay trusted: your GitHub credential, your provider keys, and abox itself.

abox keeps them apart with separate system accounts and sandboxed services, not by trusting the model. The agents run as their own account, `abox-agent`, which holds no GitHub credential. Only the `github` extension stores the GitHub credential. It gives agentd and the git gateway a git token when they fetch or push, and the agents never get it. Your own [sessions](/docs/how-to/sessions/), in direct mode, run as a separate account, `abox-dev`, which holds no GitHub credential either.

## The secrets proxy

Your agents can use an API key without ever seeing it. A command on the box gets a placeholder in place of your project's key. The secrets proxy swaps in the real key as the request leaves the box, only for the hosts you choose. It works in both modes. See [how it works](/docs/security/how-abox-protects-you/#the-secrets-proxy), or [give a repository its first secret](/docs/how-to/secrets/).

## In this chapter

| Page | What it covers |
|---|---|
| [How abox protects you](/docs/security/how-abox-protects-you/) | the secrets proxy, the accounts, the sealed credentials, the sandboxes, the consent, the limits and the review before delivery |
| [What you should do](/docs/security/what-you-should-do/) | the settings and habits that keep a box narrow, with examples |
| [Risks and responsibilities](/docs/security/risks-and-responsibilities/) | what abox does not protect against, common pitfalls, and who is responsible for what |
| [Third-party software and terms](/docs/security/third-party/) | the software abox installs or calls, where its terms are, and how Claude uses Claude Code and your own Claude subscription |

For the terms (box, agentd, extension), see [Concepts](/docs/get-started/concepts/).

**Next:** [How abox protects you](/docs/security/how-abox-protects-you/)
