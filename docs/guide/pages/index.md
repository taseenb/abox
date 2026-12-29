---
title: Pages
description: "Give an extension a page in the web UI's Settings: one TypeScript script, or static files, that ask the box through abox's page kit."
sidebar:
  order: 6
---

An extension can show a page in the web UI's Settings, for example a status, a form or a button that asks the box for something. A page is either one script, `page.ts`, or static files in the extension's `web/` folder. abox serves the page in a sandbox, and the page asks the box through abox's page kit.

**Prerequisites:** [Admin operations](/docs/guide/admin-operations/), because a page asks the box to run operations. A box you can wipe, so that you can open the page in Settings (`abox web`).

## One script: `page.ts`

A page of one script needs no `web/` folder and no HTML. The file `page.ts` (or `page.js`) at the folder's root is the page. Keep only one of the two, because abox refuses a folder with both. abox writes its `index.html`, which holds abox's stylesheet and the kit, a `<main id="page">` and the script as a module. abox also strips the script's types when it places the page. The manifest has one key for a page, `web.ops`, which lists the operations the page may ask. `abox ext init DIR --page` writes this manifest:

<!-- ext-init: init-page/extension.json -->

```json title="hello/extension.json"
{
  "format": 1,
  "id": "hello",
  "version": "0.1.0",
  "abox": ">=0.44.0",
  "name": "Hello",
  "description": "What hello gives the box and its agents, in one sentence.",
  "icon": "icon.png",
  "ops": {
    "hello": {
      "summary": "Say hello",
      "args": { "name": { "type": "string", "description": "Who to greet (world when absent)." } }
    }
  },
  "web": { "ops": ["ext.status", "hello.hello"] }
}
```

`ext.status` is one of abox's own reads, so it adds nothing to the extension's risk. `hello.hello` is the extension's own op. A page names its own op as `ID.NAME`, and the id may have dashes. The command also writes `main.ts`, which exports the op `hello`, and `icon.png`. It writes this `page.ts`:

<!-- ext-init: init-page/page.ts -->

```ts title="hello/page.ts"
// Hello's page in abox's Settings (/settings/x/hello): one script, so abox writes its index.html (the kit's CSS and
// JS, a <main id="page">, this script as a module) and strips its types when it places it. The kit's global `abox` asks
// the box only for what extension.json's web.ops declares: here the read ext.status (its answer typed by AboxReads) and
// the extension's own op hello.hello. `abox.ui` builds the markup on the kit's classes; the page has no cookie, no fetch
// and no helper of its own. Its types: `abox ext types` (abox-ext.d.ts). Its test: test/page.test.tsx, on the kit's stub.
export {}; // a module: its names are its own

const { el, row, section, status, button, failed } = abox.ui;
const page = document.getElementById("page") as HTMLElement;

/** What a call refused or failed with, as the kit's errors say it (kind: message). */
function said(error: unknown): HTMLElement {
  const e = error as { kind?: string; message?: string };
  return failed(`${e.kind}: ${e.message}`);
}

// Units: a read of the box (ext.status)
const units = el("ul", { className: "list" });
const installed = el("p", { className: "section-footer" });

async function read(): Promise<void> {
  try {
    const { extensions } = await abox.op("ext.status", { id: "hello" });
    const me = extensions[0];
    units.replaceChildren(
      ...(me?.units ?? []).map((unit) => row(unit.name, status(unit.state, unit.state === "active" ? "ok" : "warn"))),
    );
    installed.textContent = me?.installed ? `hello ${me.version} is installed.` : "hello is not installed.";
  } catch (error) {
    installed.replaceChildren(said(error));
  }
}

// Hello: the extension's own op, asked with a form (its arg name)
const who = el("input", { name: "name", placeholder: "world", maxLength: 64 });
const greeting = el("p", { className: "section-footer" });
const form = el("form", {}, el("label", {}, "Name ", who), el("button", { type: "submit", className: "xs", textContent: "Say hello" }));
form.addEventListener("submit", (event) => {
  event.preventDefault();
  void hello();
});

async function hello(): Promise<void> {
  try {
    const answer = await abox.op<{ greeting: string }>("hello.hello", who.value ? { name: who.value } : {});
    greeting.textContent = answer.greeting;
  } catch (error) {
    greeting.replaceChildren(said(error));
  }
}

// Settings shows the extension's name above the page: the page starts with its first section
page.append(
  section("units-title", "unit", "Units", ["The extension hello's units, as the box says them."],
    [button("Read again", () => void read())], units, installed),
  section("hello-title", "ask", "Hello", ["Asks the extension's own op, hello.hello."], [], form, greeting),
);
void read();
```

## TypeScript on a page

Node's own type stripping does this. When abox places the page, it runs the box's Node over each `.ts` file and writes the JavaScript. A `.ts` file under `web/` keeps its name. A one-script page's `page.ts` is placed as `page.js`. There is no build step and nothing to install. The types become spaces, so a browser's line numbers match your file's.

It strips only what Node can strip, which is erasable syntax. abox refuses `enum`, `namespace` and parameter properties. The first file that does not strip fails the add or the update before any page file moves. The error names the file, the line and the column:

```text
extension hello: its page cannot be stripped, so nothing was placed: page.ts:3:1: TypeScript enum is not supported in strip-only mode
```

`abox ext validate` strips every `.ts` file of the page with the Node on your machine and reports the same problem. If you have no Node, it notes that the box checks the page instead. abox serves a `.ts` file as `text/javascript`.

## A larger page: `web/`

A page of several files keeps them under `web/`, with its own `web/index.html`. That file loads `/kit/abox.css`, `/kit/abox.js` (a classic script) and the page's scripts. The files beside it are part of the page. They may be `.html`, `.ts`, `.js`, `.css`, `.svg`, `.json` or `.txt` files, at most 64 files and 1 MiB. abox places them at `/etc/abox/pages/ID/`, serves them at `/x/ID/`, and shows the page in Settings at `/settings/x/ID`. A script may be a module that imports its neighbours (`import "./view.ts"`). abox refuses a page that has both `page.ts` and `web/`.

A page has no inline script or style. Its policy is `script-src 'self'; style-src 'self'`, so code and rules go in files beside the page.

A page cannot use `fetch`, post a form or open a window. It asks the box only through `abox`, so a form's submit handler calls `preventDefault()`. An image is an `.svg` file of the page or a `data:` URL. Every file of a page is UTF-8 text.

## The kit

The kit defines one global, `abox`:

| Call | What |
|---|---|
| `abox.op(name, args)` | Asks for an operation that `web.ops` lists, and resolves to its answer |
| `abox.handoff(name, args)` | Begins a hand-off |
| `abox.returned`, `abox.poll(id)` | The operation a hand-off came back with, and a wait for it to end |
| `abox.openLink(url)` | Asks the UI to open an `https` link in a new tab. The link must not hold a user name or password. The UI opens one link at a time, and the admin confirms it. After a Cancel, the next call is refused for 2 seconds, so that a page cannot ask again at once. The UI needs this because it sees no click inside the page's frame |
| `abox.copy(text)` | Asks the UI to copy one line of text to the clipboard, which the page's frame cannot do. The text is plain: no line break, no control character, at most 1000 characters. The UI copies it only while it holds the admin's click, and resolves `{ copied }` |
| `abox.theme()`, `abox.onTheme(listener)` | Return `"light"` or `"dark"`, and call a listener when the theme changes |

A call that fails rejects with an `AboxError`. Its `kind` gives the reason. It is one of `refused`, `fresh-login`, `unauthorized`, `rate-limited`, `unreachable`, `http` or `unframed`.

Every helper of `abox.ui` builds markup on the classes that [The look](#the-look) names. The helpers are frozen, and a page needs no helper of its own:

| Helper | What it builds |
|---|---|
| `el(tag, props, ...children)` | An element. `props` are set as properties, a string child is text |
| `icon(kind)` | The icon `<span class="icon" data-icon="KIND">` |
| `status(text, tone)` | A `.status` with a tone (`ok`, `warn`, `error`, `info`, `running`, `paused`) |
| `row(label, ...cells)` | A `.row` with a title. A text cell is a `.value`. Put rows in `<ul class="list">` |
| `section(id, kind, title, line, actions, ...body)` | A `.section` with its header, an icon of `kind`, the lines, the action buttons and the body |
| `button(text, onclick, size = "xs")` | A button of the UI's height |
| `failed(text)` | A `<p class="alert error">`: an error message the page could not avoid |
| `command(text)` | A command in a `.command` box with a Copy button. The button copies the text shown and says Copied. A copy that fails selects the text instead |

`abox.op` is typed by the read's name. `abox.op("ext.status", { id })` answers `AboxExtStatus`. `AboxReads`, in the declarations that `abox ext types` prints, lists the reads that have a type. Any other read, and your extension's own op, has none: write `abox.op<T>("ID.NAME", args)`.

### Test a page

`ext init --page` also writes `test/page.test.tsx`, a test for vitest with jsdom, and `test/kit/` with `stub.js`, `stub.d.ts` and the kit's `abox.js`. The tests are your tooling, so `test/` never ships. `--page` writes no `package.json`, so install what the test needs and run it:

```sh
npm i -D vitest jsdom
npx vitest run
```

`installStub(window, answers, { theme, returned })` defines `window.abox` on a fake broker and returns the calls the page made, in order. `answers` maps an op's name to a value, to an `Error` (the call rejects, and its `kind` is `http` unless you set one), or to a function of the args. The stub refuses what a box refuses, with `kind: "refused"`: an op that `answers` lacks, a link that is not https or that holds a user name or password, a copy that is not one line of plain text, and a `poll` of any operation but `abox.returned`. `openLink` resolves `{ opened: true }` for any other link, and `copy` resolves `{ copied: true }` for any other text. `returned` is the operation a hand-off came back with (the page's `?op=` on a box), and `poll` answers it from `answers` under its id. `examples/page-op` in abox's repository has a page and its test.

## The look

`/kit/abox.css` gives a page the UI's own structure, so the page looks like the rest of the web UI. It offers a section with a header and one bordered list whose rows line up.

```html
<section class="section">
  <div class="section-header">
    <div><span class="icon" data-icon="repository"></span><div><h2>Repositories</h2><p>What the agents watch.</p></div></div>
    <button class="xs">Add</button>
  </div>
  <ul class="list">
    <li class="row">
      <span class="lead"><span class="icon" data-icon="repository"></span></span>
      <div class="main"><div class="title">acme/web</div><div class="meta">tests: npm test</div></div>
      <span class="status ok"><span class="icon" data-icon="ok"></span>watched</span>
      <span class="value">$1.20</span>
      <span class="actions"><button class="icon" aria-label="More"><span class="icon" data-icon="more"></span></button></span>
    </li>
  </ul>
</section>
```

The page kit has these classes: `.page-header`, `.section`, `.section-header`, `.section-footer`, `.list` and `.row` (slots `.lead`, `.main` with `.title` and `.meta`, `.status`, `.value`, `.actions`, `.detail`), `.dl` (label and value pairs, each in a `div`), `.status` with a tone (`ok`, `warn`, `error`, `info`, `running`, `paused`), `.empty`, `.surface` (a bordered box, for a form), `.alert` (a message box with a tone: `warn`, `error` or `ok`), `.badge` (with a tone: `ok`, `warn`, `error` or `info`), `.command` (a command and its Copy button), `.muted`, and buttons at the UI's heights (`.lg`, `.xs`, `.icon`). The `hidden` attribute hides an element regardless of its class.

Settings shows the page's name and its extension's icon above the page, so start the page with its first section, not a title of your own. The element `<span class="icon" data-icon="KIND">` draws one of the UI's icons in the text colour. The kinds are `repository`, `extension`, `provider`, `model`, `credential`, `memory`, `backup`, `run`, `agent`, `check`, the states (`ok`, `warn`, `error`, `info`, `neutral`, `running`, `paused`) and more.

## What a page may ask

A page may ask its own extension's operations and abox's own reads. It cannot ask another extension's operation. abox also refuses some reads to every page: a streaming operation and a callback. abox refuses a page that asks for one of abox's own writes.

A page that may ask an operation that writes makes the extension elevated, so list the operations the page needs and no more.

### A harness page

This part is for abox's own harness extensions. No other extension can have such a page. Such a page is the one exception to the refusal of abox's writes. A harness is a trusted extension that provides `agent-harness@1`. The page edits the box's harness admin files through `harness.files_write` and `harness.files_remove`. A harness that runs on a subscription names its provider, and its page may also seal that provider's API key through `provider.login`, with `id` set to that provider and to no other. A harness page may also read its harness's own sign-in with `harness.signin`, and no other page may.

A harness page writes in two steps. First it calls the write with `step: "plan"`, which answers `{digest, plan}`. Then it calls the write again with `step: "apply"` and that `digest`. A call to `provider.login` needs a login from the last 10 minutes. Without one, the call rejects with the kind `fresh-login`.

## See it before it goes near a box

```sh
abox ext preview ./hello
```

`ext preview` needs no box, no root and no consent. It serves the page on `127.0.0.1` until Ctrl-C, and prints a link such as `http://127.0.0.1:PORT/#grant=...`. Open the whole link, because the token is in its `#grant=` part.

- The page sits in the same frame as in Settings. A test holds its sandbox, referrer policy and CSP equal to the box's. A Dark/Light toggle sets the theme.
- An edit to the page shows on reload. A change to `extension.json` needs a new preview.
- The extension's own ops (listed in `web.ops`, with no `run` command) run on this machine, as `abox ext run` runs them: under Node's permission model, with the manifest's defaults and your `--set KEY=VALUE`. Their logs print on the terminal. What a box would seal or set shows by name only. An op with a `run` command needs a box.
- The box's reads (`ext.status` and the others) answer only from `--answers FILE`. The file is a JSON object from a read's name to its answer, such as `{"ext.status": {"extensions": []}}`. A read the file lacks is refused, and the refusal names the flag.
- A name outside `web.ops` is refused, as on a box.
- A hand-off and a poll are refused. A hand-off needs a box, so use `abox ext dev ./hello`.
- `abox.openLink` prints the link on the terminal and resolves `{ opened: false }`.
- `abox.copy` prints the text on the terminal and resolves `{ copied: false }`.

Node 22.18 or newer (on Node 23, 23.6 or newer) runs it. A Node below 26 gets a warning once.

```sh
abox ext validate --show ./hello
```

This prints the consent, the page's files and the operations the page may ask, all offline. The kit's TypeScript types come with `abox ext types`. The file `abox-ext.d.ts` declares the global `abox`, and `abox ext init --page --typecheck` checks `page.ts` against it. The keys are in [`web`](/docs/reference/manifest/#web).

**Next:** [Secrets](/docs/guide/secrets/)
