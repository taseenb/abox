---
title: Give a repository secrets
description: "Seal an API key on the box so a repository's code can use it on chosen hosts while the agents only see a placeholder."
sidebar:
  order: 6
---

The code your agents build and test sometimes needs an API key. abox keeps the value away from the agents while the application still uses it.

**Prerequisites:** a box with the repository added ([Add a repository](/docs/how-to/add-a-repository/)), and a **test or sandbox** key. During a run, an agent can call a bound host with the secret, as the application it tests would. So never use a production key.

## Two kinds of value

- A **secret** is sealed on the box. The agents and the files they can read see only a placeholder. It starts with the service's usual prefix, such as `sk_test_`, so a library's format check accepts it. Then come `ABOXPH` and 32 random characters. A name that the catalog does not know gets no prefix.
- A **plain value** is a setting that is not secret, such as an account id. The agents can read it.

Each value is an environment variable of its name. The agents' shell commands get it in the repository's working tree, and so do its setup and test commands. A secret's variable holds the placeholder. abox masks a plain value of 8 characters or more in what it publishes. Your own sessions (`abox claude`, `abox opencode`) get them too, in the repository's folder.

A proxy on the box swaps in a secret's real value, only for the hosts you bind the secret to. It does this only for HTTPS requests that go through it, and only in credential headers such as `Authorization`. abox sets `HTTPS_PROXY` and the certificate variables for the runs and for your sessions. A plain HTTP request, or a client that ignores the proxy variables, sends the placeholder. A value in a URL or a request body is not swapped either.

1. The request leaves the run with a placeholder.

   ![The builder's request leaves the code. The place for the secret in it is empty.](/docs/art/secret-ask-light.svg)

2. The proxy, on the same computer, puts the value in.

   ![The request is in the secrets proxy, at the end of the lane, where the secret joins it.](/docs/art/secret-added-light.svg)

3. The host answers.

   ![The request is at the service, with the secret on it.](/docs/art/secret-answer-light.svg)

4. The answer comes back with clean headers.

   ![The answer comes back to the builder with no secret. The proxy keeps it.](/docs/art/secret-clean-light.svg)

## Set a value

```sh
abox secret set acme/web STRIPE_SECRET_KEY
abox secret set acme/web BILLING_API_TOKEN --host api.billing.example.com
abox secret set acme/web STRIPE_ACCOUNT_ID --plain
```

abox asks for the value without echo, or reads it from standard input. The catalog knows the usual names and their hosts, so you need `--host` only for a name that the catalog does not know. `--host` replaces the catalog's hosts, and you can give it more than once. The value travels to the box on standard input over SSH, never in an argument.

A value takes effect at once, with no `abox config sync`. The secrets proxy restarts to use a new or removed secret. To rotate a value, run `abox secret set` again. The placeholder stays the same.

On a terminal, you can leave words out and abox asks for them. `abox secret set` offers the box's repositories, each with how many values it holds. Then it asks for the name and the value in one form. The value shows as dots while you type it. Without a terminal, a missing word is a usage error, and the value comes from standard input.

When it is done, abox prints a line such as `Set secret STRIPE_SECRET_KEY for acme/web · sent to api.stripe.com only`. The line starts with `Replaced secret` when the name already held a value. After a secret, abox reminds you to use test or sandbox keys. Add `-v` to see the log too.

A short excerpt of the catalog:

| Service | Host | Names |
|---|---|---|
| Stripe | `api.stripe.com` | `STRIPE_SECRET_KEY`, `STRIPE_API_KEY` |
| OpenAI | `api.openai.com` | `OPENAI_API_KEY` |
| npm | `registry.npmjs.org` | `NPM_TOKEN` |

Bind a secret only to the service's API host. A host that sends a request's headers back in its answer's body hands the value to the agents. A wildcard such as `*.search.example.net` binds every name under it. abox refuses a name of your local network, such as `api.lan`, because the proxy does not reach it.

## Import a dotenv file

```sh
abox secret import acme/web --from .env.test --dry-run
abox secret import acme/web --from .env.test
```

abox reads the file on your laptop. It shows the names only, with a suggestion for each: secret, plain or skip. On a terminal, you then tick the variables to import. The ones abox would import start ticked. A name that abox does not know starts unticked, because abox never makes an unknown name plain on its own. If you tick it, abox asks whether it is a secret (and for its hosts) or a plain value. `--yes` takes the suggestions and asks nothing. `--only A,B` and `--except C,D` pick variables, and `--dry-run` sends nothing.

## List and remove

```sh
abox secret list acme/web
abox secret remove acme/web STRIPE_SECRET_KEY
abox secret remove acme/web --all
```

`abox secret list` shows each name, whether it is secret or plain, a secret's hosts and the day it was last updated. It never shows a value. Without a repository, it lists every repository's values. `--all` removes every value of the repository.

If you run `abox secret remove` with no repository or name, abox asks on the box, in your terminal. It asks first for a repository that holds values, then for one of its values. With `--all`, it asks only for the repository. Without a terminal, a missing word is a usage error.

## When a request fails

A test or an app that a run starts can get an error for a request with a secret:

- **A 401 from the service** has one of three causes. The request did not go through the proxy, because the client ignores `HTTPS_PROXY` or runs in a container. Or the secret is not bound to that host: check with `abox secret list`. Or the key is wrong: set it again.
- **A certificate error** means that the client does not use the box's certificates, for example because it has its own list or pins a certificate.
- **A 403 from the proxy**, whose message says `secrets proxy: refused`, means that the request went to the box itself or to an address of its local network. The proxy does not reach either.

`sudo abox doctor` checks the proxy, its certificates and each secret's hosts.

## What abox refuses

- Names that abox and the agents' tools rely on, such as `PATH` and `HOME`.
- Names with these prefixes: `ABOX_`, `GIT_`, `GH_`, `GITHUB_`, `SSH_`, `DBUS_`, `LD_`, `XDG_` and `NODE_`. So you cannot set `NODE_ENV`. `NODE_AUTH_TOKEN` is allowed.
- The harnesses' prefixes, `ANTHROPIC_`, `CLAUDE_` and `OPENCODE_`. An API key such as `ANTHROPIC_API_KEY` is allowed, unless the box's own models use that provider's key.
- A variable that an extension on the box sets for the agents.
- The proxy's variables, such as `HTTPS_PROXY` and `NODE_EXTRA_CA_CERTS`.
- A wildcard over a public suffix, such as `*.com`.
- A plain value of more than one line, with a quote or a backslash, with a space at either end, or starting with `#` or `;`. A plain value is 4 KiB at most, and a secret 8 KiB.

abox accepts these, with a warning:

- A secret bound to the repository host's own domain. Through the proxy, the agents could act on that host with it.
- A plain value that looks like a credential. The agents could act with it, so set it as a secret.
- A short plain value. abox does not mask it in what it publishes.
- Any value on a box that serves both public and private repositories. Text in a public repository's issue could steer the agents into a private repository's values, so keep one trust domain for each box.

## What a secret does not cover

- Request signing, such as AWS Signature Version 4 or Google Cloud's.
- A protocol that is not HTTP, such as a database connection.
- A remote MCP server that needs a token.
- A container: its network does not reach the proxy.
- A client with its own certificate store or pinned certificates. Its requests to a bound host fail.

In each case the value stays on the box, and the application has only the placeholder.

## In the web UI

Configuration, then Repositories, then Values lists, adds and removes a repository's values. It also imports a `.env` file. It never shows a value. A change needs a fresh login link, and it takes effect at once.

**Next:** [Open the web UI](/docs/how-to/web-ui/)
