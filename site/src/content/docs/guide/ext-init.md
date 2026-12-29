---
title: Start with abox ext init
description: "abox ext init writes a new extension that already passes validation, with a part for each flag."
sidebar:
  order: 2
---

`abox ext init DIR` writes a new extension into `DIR`, a new or empty folder. The id is the folder's name, or the value of `--id`. What it writes passes `abox ext validate` as it is, with any combination of its flags. It needs no box and no root.

**Prerequisites:** the `abox` client on your machine ([Install the client](/docs/installation/client/)). [The extension model](/docs/guide/model/) says what the folder holds.

## The plain extension

```sh
abox ext init hello
```

The command lists what it wrote, then shows the next steps: validate the extension, run its op here, then add it to a box you can wipe.

```text
created the extension hello 0.1.0 in <DIR>/hello:
  extension.json
  icon.png
  main.ts
Next: edit the files. Each file explains what it does.
Check the extension with `abox ext validate <DIR>/hello`.
Run its op on this machine, with no box: `abox ext run <DIR>/hello op hello`.
Then add it to a box you can wipe: `abox -b BOX ext add --from <DIR>/hello`
```

The manifest has `format` (the manifest format's number, always 1 today), the four identity keys, the icon and one admin operation, `hello`, with no command. `icon.png` is abox's placeholder: replace it with your own ([the icon](/docs/guide/model/#the-icon)).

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

`main.ts` is the entry. For the op (`abox ext op hello hello name=you`), abox runs its export `ops.hello` under the extension's own account, with the box's Node. Node strips the types, so there is no build:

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

## What each flag adds

| Command | Files | The manifest gains |
|---|---|---|
| `abox ext init DIR` | writes `extension.json`, `icon.png` and `main.ts` | the op `hello` |
| `--service` | `main.ts` gains the service and its check | a `services.heartbeat` service and a doctor check of it (`checks[].name`) |
| `--compose` | adds `compose.yaml` | an option, the pinned Redis image, an environment variable for the service, a data owner and an agents' variable |
| `--page` | adds `page.ts`, a one-script page, `test/page.test.tsx`, and the kit's `abox.js`, `stub.js` and `stub.d.ts` in `test/kit/` | `web.ops`, which lets the page read the extension's units and ask its own op, and an `abox` range (`>=0.44.0`) |
| `--skill` | adds `skills/ID/SKILL.md`, a skill for the box's agents | nothing |
| `--typecheck` | adds `tsconfig.json`, `package.json`, `abox-ext.d.ts` (`abox ext types --for DIR`) and `extension.schema.json` | `$schema`, which lets an editor check the file as you type |
| `--provides K` | implies `--service` and `--typecheck`, adds the contract's files under `contracts/`, its programs, its tests (`npm test`, Node 26) and a `README.md` | the service, `provides.K`, a data folder and, for `repo-host@1`, an `abox` range (`>=0.44.0`) |

`--typecheck` and `--provides` write `abox-ext.d.ts` from the manifest, so it holds your own `Options`, `NAMEArgs`, `Ops`, `Services` and `Checks` as well as the fixed types. `NAMEArgs`, `Ops`, `Services` and `Checks` list only the operations, services and checks that `main.ts` implements, those with no command. Run `abox ext types --for . --out abox-ext.d.ts` again after you change `extension.json`. The rules:

- An option with a default is always set, so its key is required.
- An object option is optional, unless one of its keys has a default. Its `required` keys are required when the object is given.
- Each op argument is optional. A secret is a string, and an enum is a union.
- `NAMEArgs` is the op's name in PascalCase plus `Args`. Two ops that give one name are refused.
- Without `--for`, `Ops`, `Services` and `Checks` accept any export, and `args` is `any`.

Flags combine. `--provides` takes `trigger@1` or `repo-host@1`, once. abox refuses it together with `--compose`. `memory@1` has no template. [Services](/docs/guide/services/), [Contracts](/docs/guide/contracts/) and [Pages](/docs/guide/pages/) show each part.

## The schema and the assistant's skill

```sh
abox ext schema --out extension.schema.json
abox skills export abox-extension-developer --dir ~/.claude/skills
```

`abox ext schema` writes the manifest's JSON Schema for your editor. After `abox update`, run it again. `abox skills export abox-extension-developer --dir DIR` writes a skill that teaches an AI coding assistant to write, validate and add an extension for this abox version. `DIR` is the folder that your assistant reads skills from (`.agents/skills` by default). The skill is for your assistant, not for a box's agents. After `abox update`, replace the skill with the new version's: run `abox skills export abox-extension-developer --dir DIR --force`.

Every flag is in [abox ext init](/docs/reference/cli/ext/#abox-ext-init).

**Next:** [Services](/docs/guide/services/)
