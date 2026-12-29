---
title: Secrets
description: "Declare the credentials an extension owns: abox seals them, a service reads them, the agents never do."
sidebar:
  order: 7
---

`credentials` are the extension's own secrets. abox seals them in its store, and the agents never see them.

**Prerequisites:** [Services](/docs/guide/services/).

## The name

A credential's name is the extension's id with its dashes changed to underscores, followed by a name of your own: `ID_NAME`. For `my-tool`, that gives `my_tool_api_key`. `abox ext validate` refuses any other name.

## Two ways to get a value

Each credential has exactly one of these two keys:

- `generate`: abox generates the value once. The only generator is `hex32`, which makes 32 random bytes and writes them as 64 hex characters.
- `supplied: true`: only the admin can provide the value, with `sudo abox auth set NAME`. A service loads it once it is sealed.

`unless_data` names a data folder. While the credential is not sealed and that folder holds data, abox makes no new value. The apply then fails and shows the command that seals the credential. A database's password is a typical credential of this kind. `keep_with_data` keeps a generated credential together with the data. A supplied credential, or one kept with the data, survives `abox ext remove` and is deleted by `abox ext purge`.

`when` gives the option values under which the extension uses the credential. Under any other value, abox shows the credential as not used, and neither abox nor the doctor asks for it.

## Who reads it

A system service and an [admin operation](/docs/guide/admin-operations/) read the credentials listed in their own `credentials`, as files at `$CREDENTIALS_DIRECTORY/NAME`. Nothing else in the extension can read them: not a check, a data hook or a service that runs as the agents.

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A service that reads an API key the admin seals.",
  "icon": "icon.png",
  "credentials": {
    "my_tool_api_key": { "supplied": true },
    "my_tool_session_secret": { "generate": "hex32" }
  },
  "services": {
    "serve": {
      "network": true,
      "credentials": ["my_tool_api_key", "my_tool_session_secret"]
    }
  }
}
```

```ts title="main.ts"
import { readFileSync } from "node:fs";
import type { Service } from "abox:ext";

export const services: Record<string, Service> = {
  async serve(ctx) {
    const apiKey = readFileSync(`${process.env.CREDENTIALS_DIRECTORY}/my_tool_api_key`, "utf8").trim();
    ctx.log(`serving with a key of ${apiKey.length} characters`); // never log the key itself
    await new Promise((stopped) => ctx.signal.addEventListener("abort", stopped, { once: true }));
  },
};
```

In this example, abox makes `my_tool_session_secret`. `my_tool_api_key` waits until the admin seals it:

```sh
sudo abox auth set my_tool_api_key
```

abox starts the service at the add, before the admin seals `my_tool_api_key`, and the credential's file is then missing. A real service checks for the file and waits, or logs what is missing. When the admin seals the value, abox restarts the service with it.

On a terminal, abox asks for the value on a masked line, and `sudo abox auth set` alone offers the credentials that the installed extensions declare. Without a terminal, the name is required and the value comes from `--secret-file`. From your laptop, `abox auth set my_tool_api_key --secret-file PATH` reads the file on the laptop. The file holds `my_tool_api_key=VALUE` lines, and `-` means your standard input. abox sends the value to the box on the remote command's standard input, never in an argument. Each command sets one secret. `abox provider login` and `abox model set` take `--secret-file` the same way.

## An operation can seal one

An [admin operation](/docs/guide/admin-operations/) can seal a supplied credential. List it in the operation's `seals` and answer `seal: {NAME: VALUE}`. abox seals it in its own store. The value never reaches the answer shown to the admin, the audit trail or a log.

A credential's `set_by` key names the extension's own operation that tests and seals it. `sudo abox auth set NAME` then refuses that credential and names the operation's command instead.

## What redaction covers

An operation's standard error (its log) shows each `secret` argument as `<secret KEY>`. This covers the value as it came, each line of a multi-line value (a PEM), and their JSON-escaped forms, as `JSON.stringify` prints them without the quotes. Redaction does not cover:

- a value, or a line of a value, under 8 bytes, and a secret that is not a string;
- any other form of the value, such as base64, URL-encoded text or a part of the value;
- standard output, which is the operation's answer and is never rewritten. An answer that holds a secret argument's value outside `seal` applies nothing.

So an operation must not print its secrets. Redaction catches a slip. It is not a way to log secrets.

## Check them

`abox auth test [ID]` runs an extension's `test` operation, a plain read that checks the credentials the extension holds. Without an ID on a terminal, it asks which extension to test, and `every extension` is the first choice. Without a terminal, it tests every extension that declares such an operation.

The service in this example has `network: true`, which makes it elevated. The keys are in [`credentials`](/docs/reference/manifest/#credentials).

**Next:** [Data and backups](/docs/guide/data/)
