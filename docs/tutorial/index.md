---
title: Tutorial
description: "Build your first extension in four steps, from abox ext init to the hello-world example."
sidebar:
  order: 0
---

You build an extension called `hello`. It has an admin command that says hello, an option, and a file that follows the option. It is three files: `extension.json`, `main.ts` and its icon, `icon.png`. At the end it is `examples/hello-world` of the abox repository. It has no service, no check and no page. [Services](/docs/guide/services/), [Checks and health](/docs/guide/checks/) and [Pages](/docs/guide/pages/) add those.

**Prerequisites:** the `abox` client on your machine ([Install the client](/docs/installation/client/)). Steps 1 to 3 need no box and no root. Step 4 needs a box you can wipe ([Install a box](/docs/installation/install-a-box/)).

## 1. Create it

```sh
abox ext init hello
```

`abox ext init` lists the files it wrote and the next steps:

```text
created the extension hello 0.1.0 in hello:
  extension.json
  icon.png
  main.ts
Next: edit the files. Each file explains what it does.
Check the extension with `abox ext validate hello`.
Run its op on this machine, with no box: `abox ext run hello op hello`.
Then add it to a box you can wipe: `abox -b BOX ext add --from hello`
```

The files:

- `extension.json` is the manifest. `format` is the manifest's format (1). `id`, `version`, `name` and `description` identify the extension, and `icon` names its icon. `ops.hello` declares an admin operation that has no command.
- `icon.png` is abox's placeholder icon. Replace it with the extension's own: a PNG of exactly 256 × 256 pixels, at most 64 KiB ([the icon](/docs/guide/model/#the-icon)).
- `main.ts` is the entry. abox runs its export `ops.hello` for that operation. Node strips the types on the box, so there is no build.

`extension.json`:

<!-- ext-init: init-plain/extension.json -->

```json title="hello/extension.json"
{
  "format": 1,
  "id": "hello",
  "version": "0.1.0",
  "name": "Hello",
  "description": "What hello gives the box and its agents, in one sentence.",
  "icon": "icon.png",
  "ops": {
    "hello": {
      "summary": "Say hello",
      "args": { "name": { "type": "string", "description": "Who to greet (world when absent)." } }
    }
  }
}
```

`main.ts`:

<!-- ext-init: init-plain/main.ts -->

```ts title="hello/main.ts"
// Hello's entry. For each declaration of extension.json with no command, abox's runner imports this file and calls
// its export of that name (ops.hello for ops.hello), as the extension's own account, in abox's sandbox, with the box's
// Node: it strips the types, so there is no build. The `import type` is erased too (`abox ext types --for DIR` prints
// the types of this folder's extension.json: Ops, Options).
import type { Ops } from "abox:ext";

export const ops: Ops = {
  // abox -b BOX ext op hello hello name=you: the result is what it returns; ctx.log writes to the admin's terminal
  hello({ args }, ctx) {
    const name = args.name || "world";
    ctx.log(`saying hello to ${name}`);
    return { greeting: `Hello, ${name}!` };
  },
};
```

Check it:

```sh
abox ext validate ./hello
```

It prints `ok hello 0.1.0 sha256:…`, then `note:` lines:

```text
note: whether its id is one of abox's own extensions': checked when it is added
note: the entry's exports are checked on the box before it is added, because this machine has no Node 26
```

`ok` means the manifest decodes strictly and every rule passes. The `sha256:` value is the digest of the whole tree. It changes when any file changes. Later you use it, as `--digest`, to add exactly the tree you reviewed. A `note:` line reports something that only a box can settle. With Node 26 on your machine, the second note is gone, because `validate` imports `main.ts` and checks that it exports what the manifest declares. When a rule fails, you get one problem on each line, with its place in the file.

## 2. Write the operation

An operation has two halves. The manifest declares it: what an admin may ask, which arguments it takes and how long it may run. `main.ts` holds what it does. Neither file names the other. An operation with no `run` calls the export of its name.

Change the manifest. abox checks the name before the program runs, and the operation is limited to 10 seconds:

```json title="hello/extension.json"
{
  "format": 1,
  "id": "hello",
  "version": "0.1.0",
  "name": "Hello",
  "description": "An admin command that says hello.",
  "icon": "icon.png",
  "ops": {
    "hello": {
      "summary": "Say hello (optionally to a name) and log it on the caller's terminal",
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

Then change `main.ts`. The export receives the request, `{ args, options, box }`, and a context. The `log` function of the context writes to the caller's terminal. What the export returns is the operation's result:

```ts title="hello/main.ts"
import type { Ops } from "abox:ext";

export const ops: Ops = {
  hello({ args }, ctx) {
    const message = args.name ? `hello world, ${args.name}` : "hello world";
    ctx.log(`hello: ${message}`); // stderr: shown on the admin's terminal (the CLI), dropped by the web
    return { message };           // the result: shown to the admin, on the CLI and in the web UI
  },
};
```

A throw fails the call. The message goes to stderr and the exit code is 1. To refuse politely, return `{ error: "why" }`. The page [Admin operations](/docs/guide/admin-operations/) has the rest of the rules.

Run `abox ext validate ./hello` again. Next, see what adding the extension would mean, without a box:

```sh
abox ext validate --show ./hello
```

The risk is `low`. The extension has no package and no network, and nothing of yours runs as root. The operation is a read, so abox does not audit it.

## 3. Add an option and a file

An option is a value the admin sets, and a file can follow it. In `extension.json`, add the option `greeting` and a file whose text is in the manifest as `content`. abox places the file at `target` and, with `render: true`, fills in the placeholders. `format` is optional and 1 when absent, so this version leaves it out:

<!-- example: hello-world/extension.json -->

```json title="hello/extension.json"
{
  "id": "hello",
  "version": "0.1.0",
  "name": "Hello",
  "description": "An option, a file that follows it and an admin command that says hello.",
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
      "target": "/etc/abox/ext/hello/greeting.conf",
      "mode": "0644",
      "render": true,
      "content": "# Written by the hello extension from its option `greeting`.\n# Change it with: abox ext set hello greeting=\"...\" (abox rewrites this file).\ngreeting={{options.greeting}}\n"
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

The option has a type, a format, a default and a description. `{{options.greeting}}` becomes its value in the file. `content` is a string, and abox writes it as it is. A larger file would sit in your folder, and `source` would name it instead.

The operation gets the options too, as the admin set them. Make it say the greeting:

<!-- example: hello-world/main.ts -->

```ts title="hello/main.ts"
import type { Ops } from "abox:ext";

export const ops: Ops = {
  hello({ args, options }, ctx) {
    const greeting = String(options.greeting);
    const message = args.name ? `${greeting}, ${args.name}` : greeting;
    ctx.log(`hello: ${message}`); // stderr: shown on the admin's terminal (the CLI), dropped by the web
    return { message };           // the result: shown to the admin, on the CLI and in the web UI
  },
};
```

Run `abox ext validate ./hello` once more. The extension is three files. Then run the operation on your machine, with no box (it needs Node 22.18 or newer):

```sh
abox ext run ./hello op hello name=Ada
```

## 4. Add it to a box you can wipe

```sh
abox ext add --from ./hello
```

abox checks the folder, shows what it will do, and then asks `Install hello? [y/N]`. After you answer yes, and before it applies anything, abox imports `main.ts` as the extension. If `ops.hello` is missing, abox refuses the add and names the export. List the extension's operations, as its consent showed them:

```sh
abox ext ops hello
```

Run the operation:

```sh
abox ext op hello hello name=Ada
```

It prints the result:

```json
{
  "message": "hello world, Ada"
}
```

The line `hello: hello world, Ada` is the operation's log, and it shows on the CLI only.

Change the option. abox shows the change and the plan, asks you to confirm, and writes the file again:

```sh
abox ext set hello greeting="good morning"
```

Run the operation again, and it says the new greeting. Then remove the extension:

```sh
abox ext remove hello
abox ext purge hello
```

`remove` deletes the extension's file. `purge` deletes its data too. This extension keeps no data, so after the `remove` the `purge` prints `hello keeps no data on this box, so there is nothing to purge`.

## Publish it

Raise `version` to `1.0.0`, push the folder to a public git repository, and tag it `v1.0.0`. An admin adds it with:

```sh
abox ext add --from https://github.com/OWNER/REPO@v1.0.0
```

What you built is `examples/hello-world` in the abox repository: `extension.json`, `main.ts`, `icon.png`, a `README.md` and a test. The repository's `examples/` holds two more, `page-op` and `mcp-server`. [Publishing](/docs/guide/publishing/) has the details.

**Next:** [Services](/docs/guide/services/)
