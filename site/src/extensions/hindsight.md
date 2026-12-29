## Why and how

Memory gives the agents long-term memory. There is one memory bank per repository, shared by every agent that works in it, parallel runs included.

It runs Hindsight and its PostgreSQL as a Compose project on the root Docker engine, so it brings the `docker` extension. The agents reach it through its plugin: wired into Claude as hooks and an MCP server, or loaded by OpenCode.

## Add it

The installer asks `Enable Memory (long-term memory for the agents, about 2 GB)? [y/N]`. You can also add it later:

```sh
abox ext add hindsight
abox ext status hindsight
```

## Its page

The web UI's Settings has a **Memory** tab: its unit's state and whether its API answers, the port of its web UI and the tunnel to it, its model and whether that provider's key is sealed, a bank per repository (enabled or not), and the last whole-box backup with Memory's part. The page asks only abox's reads (the extension's status, the models and providers, the repositories, the backup's status): it changes nothing and never shows a key.

## Its model

The model Memory itself uses is the option `llm` (a `provider` and a `model`) if you set one, else the small model, else the default model. It also takes `base_url`, an OpenAI-compatible endpoint for a provider abox does not know, and `reasoning` (`none`, `low`, `medium` or `high`). Memory speaks the OpenAI, Anthropic and Gemini APIs, so its provider must use one of them. The plan refuses to go ahead without a usable model and key.

```sh
abox ext add hindsight --set llm.provider=<provider> --set llm.model=<model>
```

## Its ports

The web UI is on the box's `127.0.0.1:9999` and the API on `127.0.0.1:8888`. To open the UI from your laptop, tunnel to it:

```sh
ssh -N -L 9999:127.0.0.1:9999 ADMIN@BOX
```

To move the UI to another port:

```sh
abox ext set hindsight ports.ui=9998
```

`ports.api` moves the API, which the agents' plugin calls.

**Neither the UI nor the API has an access key.** Any process on the box can use them.

## Cost and backup

Memory's model costs are not included in abox's cost totals: check your provider. The nightly backup includes Memory's data.

## Remove and purge

```sh
abox ext remove hindsight
abox ext purge hindsight
```

`remove` keeps `/var/lib/hindsight` and its database password. `purge` deletes them. See [Add, remove and purge an extension](/docs/how-to/extensions/).
