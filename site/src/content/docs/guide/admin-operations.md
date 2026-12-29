---
title: Admin operations
description: "Declare what an admin may ask of a running extension. Each operation is an export of main.ts or a command that abox runs as the extension, and abox reads its answer."
sidebar:
  order: 5
---

`ops` declares what an admin may ask of the extension while it runs, such as linking an account, sealing a key or switching a mode. Each operation is your own code: an export of `main.ts`, or a command. When an admin asks, abox runs the operation as the extension and reads its answer.

An admin asks for an operation as `ID.NAME`. They can do it from the CLI with `abox ext op ID NAME`, from the web UI, or from the extension's own page. The consent lists each operation, so an admin knows what they allow. `abox ext ops ID` lists an installed extension's operations.

**Prerequisites:** [Start with abox ext init](/docs/guide/ext-init/), which writes an extension with one operation.

## An operation in `main.ts`

This `hello-world` extension has one option, one file that follows that option, and one operation. The manifest declares the operation and leaves out `run`:

```json title="hello-world/extension.json"
{
  "id": "hello-world",
  "version": "1.1.0",
  "name": "Hello world",
  "description": "A first example extension: an option, a rendered file and an admin command that says hello.",
  "icon": "icon.png",
  "options": {
    "greeting": {
      "type": "string",
      "format": "non-empty",
      "default": "hello world",
      "description": "What the hello command says (and what greeting.conf holds)."
    }
  },
  "files": [
    {
      "target": "/etc/abox/ext/hello-world/greeting.conf",
      "mode": "0644",
      "render": true,
      "content": "# Written by the hello-world extension from its option `greeting`.\n# Change it with: sudo abox ext set hello-world greeting=\"...\" (abox rewrites this file).\ngreeting={{options.greeting}}\n"
    }
  ],
  "ops": {
    "hello": {
      "summary": "Say the greeting (optionally to a name) and log it on the caller's terminal",
      "timeout_s": 10,
      "args": {
        "name": {
          "type": "string",
          "description": "Who to greet (optional).",
          "pattern": "^[A-Za-z0-9 ._-]+$",
          "max_len": 64
        }
      }
    }
  }
}
```

An operation with no `run` is the export `ops.NAME` of your folder's `main.ts` (or `main.js`, the entry). abox runs its own runner as the extension, in the operation's unit. The declaration sets the account, the sandbox, the network, the credentials and the timeout, never the code. The runner reads the request, calls the export and writes the answer. So `main.ts` holds only what the operation does:

```ts title="hello-world/main.ts"
import type { Ops } from "abox:ext";

export const ops: Ops = {
  hello({ args, options }, ctx) {
    const greeting = String(options.greeting);
    const message = args.name ? `${greeting}, ${args.name}` : greeting;
    ctx.log(`hello-world: ${message}`); // stderr: shown on the admin's terminal (the CLI); the web drops it
    return { message };                 // the operation's result: shown on the CLI and in the web UI
  },
};
```

What the export returns is the `result`. To seal, set or hand off, return `ctx.answer({ result, seal, set, handoff })`. To refuse, return `{ error: "why" }`. `abox ext op` prints the error and exits with 1. A throw fails the call: the message goes to stderr, the exit code is 1, and abox applies no answer. If the entry has no export of that name, the call fails with `main.ts exports no op "hello"`. `abox ext validate` and adding the extension both find this problem earlier.

Node erases `import type { Ops } from "abox:ext"`, so the box needs nothing from it. `abox ext types --for . --out abox-ext.d.ts` writes the types for your editor, with your own `Options` and `Ops`. Run it again after you change `extension.json`.

## An operation with a command

An operation that is not your entry's code sets `run` to a list of words, as a service does. It names a package's program or a Node file of your own. abox runs it as the extension, in the same unit. The request is one JSON object on its standard input, and the answer is one JSON object on its standard output:

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "An admin command that is a program of its own.",
  "icon": "icon.png",
  "ops": {
    "hello": {
      "summary": "Say hello and log it on the caller's terminal",
      "run": ["{{node}}", "{{ext.dir}}/hello.ts"],
      "timeout_s": 10
    }
  }
}
```

```ts title="hello.ts"
import { readFileSync } from "node:fs";

const request = JSON.parse(readFileSync(0, "utf8")); // { op, args, options, box }
process.stderr.write("hello\n");                      // the log line: the admin's terminal on the CLI
process.stdout.write(JSON.stringify({ result: { message: `hello ${request.args?.name ?? "world"}` } }));
```

What follows holds for both forms.

## How to declare it

An operation's name has lowercase letters, digits and `_`, starts with a letter, and is 32 characters at most. Every operation needs a `summary` of 120 characters at most, which the consent and `abox ext ops` show.

Set `write: true` on an operation that changes something. The web UI then applies the rules of a write, and abox audits each call.

A hand-off sends the admin's browser to another site and back, for example to create an account there. The operation that begins it sets `write: true` and `handoff`: `{ "callback": "NAME", "origins": ["https://HOST"] }`, with 4 origins at most. The operation NAME finishes it: it sets `callback: true`, has no `args`, and is not a write. Only the web UI's hand-off route asks for it. The keys are in [`ops`](/docs/reference/manifest/#ops).

## Where it runs

An operation runs in a transient unit, `abox-op-ID_NAME-…`, under the extension's own account and in the same sandbox as the extension's services. It has the network only with `network: true`, and it never reaches the local network. It gets only the credentials listed in `credentials`. It never runs as root. `timeout_s` limits how long it runs, from 1 to 900 seconds. The default is 60 seconds.

## What it is given

A command gets the request `{op, args, options, box}` as one JSON object on its standard input. Your export gets `{args, options, box}` as its first argument and `ctx` as its second. `box` is empty unless the web asked for the operation. abox checks `args` first: the type, `max_len` (4096 at most), the `enum` and the `pattern`. A `secret` argument never appears in a command line, the audit or a log. It reaches the program in the request only. From the CLI, it comes from `--secret KEY=PATH` or `--secret KEY=-`. When you run `abox ext op ...` from your laptop, abox reads the file, or your standard input, on the laptop and sends it to the box on the remote command's standard input. On the box, `--secret` can be given more than once. From your laptop, a command takes one secret at most.

abox refuses an argument that does not match its `pattern` and shows the argument's `description`. So write the description as the fix: `app_id does not match its pattern: The App's numeric App ID (...), not its name.`

## What it answers

The answer is one JSON object, 1 MiB at most, with these keys and no others: `result`, `seal`, `set` and `handoff`. An export returns the `result`, or `ctx.answer(...)` to return the other keys. A command writes the object on its standard output. A throw, or a command's non-zero exit, fails the call, and abox drops the answer.

A refusal is an answer. An export returns `{ error: "why" }`. A command exits with 0 and writes `{"result": {"error": "why"}}`. `abox ext op` prints the error and exits with 1.

`seal` and `set` work only for the names that the operation's `seals` and `sets` declare, and abox audits those writes. A `sensitive` operation needs a fresh login in the web UI. abox refuses an answer that holds a `secret` argument's value (4 bytes or more) anywhere but in `seal`.

A hand-off works only in the web UI, and the CLI refuses it. A page begins one with `abox.handoff("ID.NAME", args)`. The request's `box` then holds `web_origin` and `callback_url`. The first operation answers `handoff: { action, fields, keep }`:

- `action` is an `https` URL at one of its `origins`. abox adds its own `state` to it, so an action or a field with that name is refused.
- `fields` are the form's hidden fields.
- `keep` is an object of 4 KiB at most, which abox holds and never gives the browser. Put no secret in it.

The callback operation gets `{ code, kept }` as its `args`: the other site's code, and what `keep` held.

## An operation named `test`

`abox auth test [ID]` runs an extension's `test` operation and shows how it went. The operation must be a plain read: declare it without `write`, `sensitive`, `seals`, `sets`, `handoff` or `callback`. `abox auth test` gives it no arguments. `-v` adds the operation's whole answer.

The result can name each part that the operation tested, as `{ PART: { kind?, error?, warning?, rejected?, status? } }`. To fail the test, also return `ok: false`, or return an `error` at the top of the result.

The install runs the operation on a credential that `--credential` gives, before it seals the credential. The operation then gets that credential only. If a part has `rejected: true`, the install does not seal the credential and shows the part's `error`. A test of one credential that names no part can put `rejected` and `error` at the top of the result. Set `rejected` only when the service refuses the credential itself, or when the credential cannot be read. Do not set it for no network, a rate limit or a missing permission. Set `status`, such as `"not used"`, on a part that the operation did not test. If every part has one, the install seals the credential and says that it was not tested. In TypeScript, the type `TestResult` of `abox:ext` holds these fields.

| When | `abox auth test` prints |
|---|---|
| the test passes | `✓ ID: its credentials work (PART: KIND)` |
| a part has a `warning`, and the test passes | one more line, `! ID: WARNING` |
| the result has a top-level `error` | `✗ ID: ERROR` |
| the result has `ok: false` and a part has an `error` | `✗ ID: PART: ERROR` |
| the result has `ok: false` and no part has an `error` | `✗ ID: its test failed. Run it again with -v to see its answer` |
| the operation throws, or its command exits non-zero | `✗ ID: ` and why the call failed |
| every credential the extension uses has [`set_by`](/docs/guide/secrets/#an-operation-can-seal-one), and none is set yet | `! ID: not connected yet. Run COMMAND`. The operation does not run |

A part's `error` alone does not fail the test: without `ok: false`, abox prints that the credentials work.

`abox auth test` exits with 1 when a test fails or an extension is not connected yet. For a credential without `set_by`, the operation runs even when the credential is not set: its file is then missing, so return an `error` that says so.

## A command word and a guided setup

Your operations can have a command of their own. The manifest's [`commands`](/docs/reference/manifest/#commands) adds one word, `abox WORD`, with a default read and verbs that run your operations. [`setup`](/docs/reference/manifest/#setup) adds a guided setup, run by `abox ext setup ID` and the install: a choice, then steps that show a read, run an operation (asking its arguments, reading a key file on the user's machine) or hand off to the web. Both add no power, because each step is something `abox ext op` can already do. An operation that hands off cannot run from the CLI, so a setup's `handoff` step opens it in the web page. In the web's Settings, the **Operations** button runs any of your operations from a form made from its `args`.

## Refused

abox refuses a shell as the first word of `run`, a `$` in any word, and more than 16 operations or 16 arguments.

The keys are in [`ops`](/docs/reference/manifest/#ops).

**Next:** [Pages](/docs/guide/pages/)
