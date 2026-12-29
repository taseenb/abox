# Developing abox

This guide is for everyone who changes abox's code, whether you type it yourself or a coding agent does. It takes you from a fresh clone to a
pull request. [CONTRIBUTING.md](CONTRIBUTING.md) says which changes are welcome, and [AGENTS.md](AGENTS.md) is the short map that an agent reads first.

- [Set up](#set-up)
- [How abox is built](#how-abox-is-built)
- [Make a change](#make-a-change)
- [Where to change what](#where-to-change-what)
- [Test](#test)
- [Rules for the code](#rules-for-the-code)
- [Rules for the words](#rules-for-the-words)
- [Commit and open a pull request](#commit-and-open-a-pull-request)
- [When something fails](#when-something-fails)
- [The website and the releases](#the-website-and-the-releases)

## Set up

You need:

| Tool | Version | For |
|---|---|---|
| [Go](https://go.dev/dl/) | the `go` line of `cli/go.mod` (any recent Go downloads it by itself) | the CLI, `cli/` |
| [Node](https://nodejs.org/) and npm | 26 or later (an older one fails the web UI's tests) | the daemon, the web UI, the website and the docs |
| Bash, Git, curl, jq, rsync and Python 3 | any | the scripts and their tests (Bash 3.2 of macOS is enough) |
| Docker | any recent | on a Mac: the test suites that need Linux |

On Ubuntu or Debian: `sudo apt install git curl jq rsync python3 libatomic1` (Node needs the last one).

You don't need a box, a GitHub App or a model's key. The tests bring their own fakes of all three.

```sh
git clone https://github.com/taseenb/abox && cd abox
(cd runner && npm ci)
(cd web && npm ci)
bash tests/fast.sh go runner      # a few minutes: a clean clone passes
bash scripts/build.sh --host      # the abox binary of your computer, in dist/
```

To see the web UI with example data and no box: `cd web && npm run dev:fixture`, then open the link that it prints. When another program has the port, it says how to take
another one. More in [web/README.md](web/README.md).

## How abox is built

abox has two programs. The **CLI** (`cli/`, Go) runs on your computer and on the box: it installs abox, manages accounts, units, credentials and
extensions, and checks the box. The **daemon** (`runner/`, TypeScript), agentd, runs on the box: it reads commands from GitHub, starts agents, tests
their work and opens pull requests.

Around them:

- **Extensions** (`extensions/`) add everything that depends on another product: GitHub, OpenCode, Claude Code, Docker, Memory. An extension declares what it
  needs in `extension.json`, and abox does the privileged work for it.
- **Contracts** (`contracts/`) are the interfaces between abox and its extensions, such as `trigger@1` and `repo-host@1`. The core knows only the
  contracts. No file of the core names an extension.
- **The web UI** (`web/`) shows a box. **The website** (`website/`) and **the user docs** (`site/`) are static pages.

The agents run in an account of their own that holds no GitHub credentials. Most of abox's design follows from that rule. Read
[docs/architecture.md](docs/architecture.md) and [docs/security.md](docs/security.md) before you change accounts, units, credentials, or what the daemon
publishes. [AGENTS.md](AGENTS.md#layout) lists each folder.

## Make a change

1. **Branch** from `main`.
2. **Find the place.** The table below names it for the usual changes.
3. **Change the code and its test together.** Keep one change in one commit.
4. **Ask which tests it needs, and run them:**

   ```sh
   bash tests/select.sh      # prints the command for everything that differs from main (on a Mac also one for a container)
   bash tests/fast.sh go docs    # for example
   ```

   While you work, run a single package or file:

   ```sh
   cd cli && go test -tags aboxtesthooks ./internal/diag/...
   cd runner && npx tsx --test --test-force-exit --test-timeout=120000 --import ./test/isolate-host.ts test/controlsock.test.ts
   cd web && npx vitest run src/app.test.tsx
   ```

5. **Update the docs** that your change makes untrue or incomplete, in the same commit. When users will notice the change, add a line to
   [CHANGELOG.md](CHANGELOG.md), below `## Unreleased` at its top. Add that heading if it is missing.
6. **Commit**, and open a pull request.

## Where to change what

| To change | Look in | Remember |
|---|---|---|
| A command, its flags or its help | `cli/internal/cmds/` (one folder for each command), the logic in `cli/internal/ops/` or the package it names | A command that takes a word or an option has an example. A client draws the box's JSON answer, so what a new option shows must be in it. The CLI reference is generated from the help: record it again (see [Recorded output](#recorded-output)) |
| A check of `abox doctor` | `cli/internal/diag/` | |
| Install, upgrade, uninstall | `cli/internal/life/`, `cli/internal/apply/` | Needs the replays |
| Accounts, units, the firewall | `cli/internal/box/`, `systemd/`, `config/firewall.nft` | Read `docs/security.md`. Run the privileged suite |
| A configuration key | `config/config.json`, its type in `cli/internal/box/` and `runner/src/config.ts` | A row in `docs/reference.md` |
| How a task or a run behaves | `runner/src/daemon/` (threads, states), `runner/src/run/` (one run) | Add an e2e case for what people see |
| What an agent is told | `config/prompts/`, `config/roles/`, `config/agents/` | |
| The web UI | `web/src/`; its data in `runner/src/observe/` and `runner/src/web/` | The browser never gets a secret or a raw file |
| An extension | `extensions/ID/`; its own tests in `extensions/ID/test/` | |
| A contract | `contracts/NAME@N/` | Then `node scripts/dev/kit.mjs`, which writes the copies |
| Colours, fonts, marks, drawings | `brand/` ([brand/README.md](brand/README.md)) | Then `node brand/build.mjs`. Never edit what it generates |
| The user docs | `site/src/content/docs/` | |
| The website's words | `website/src/copy.ts`, `copy-sections.ts` | [brand/voice.md](brand/voice.md) |

A new extension needs no change in this repository. Start with `abox ext init` in a repository of your own and
[the guide for authors](https://abox.my/docs/guide/).

## Test

No test runs on GitHub. Everything runs on your computer, so the tests must be fast, and you run only those that your change needs.

### The kinds of test

| Kind | Where | Run |
|---|---|---|
| Go unit and integration | beside the code in `cli/` | `bash tests/fast.sh go` |
| Daemon and extensions | `runner/test/`, `extensions/*/test/` | `bash tests/fast.sh runner` |
| End to end: the real daemon with a fake GitHub and fake models | `runner/test/e2e-*.test.ts` | `bash tests/fast.sh e2e`, or one file: `e2e:rl-a` |
| Web UI and extension pages | `web/src/`, `extensions/*/test/*.test.tsx` | `bash tests/fast.sh web-unit` |
| Shell suites: the installed CLI against stubs of the system | `tests/NAME.test.sh` | `bash tests/fast.sh NAME` |
| Replays: whole commands compared with a recording | `cli/testdata/golden/` | `bash tests/fast.sh replay:GROUP` |
| Root's work: accounts, sandboxes, credentials | `tests/privileged.test.sh` | `bash scripts/dev/privileged/run.sh` (Docker) |

The shell suites and the replays need Linux. On a Mac, run them in a container, with the command in quotes:

```sh
scripts/dev/linux-gate/gate.sh one 'bash tests/fast.sh doctor replay:diag'
```

Everything at once, on your last commit, takes much longer. The maintainer runs it before each release:

```sh
SRC_MODE=commit scripts/dev/linux-gate/gate.sh all 'bash tests/gate.sh'
```

On a clean tree, a check that has passed on the same files is skipped and prints `CACHED`. `NO_CACHE=1` runs it again.

### Write a test

- Test what abox promises, at the cheapest level that proves it. Don't repeat another test.
- Break the code once and see the test fail. `scripts/dev/mutate/mutate.py` does that for you and puts the code back.
- Never wait for a time. Use a fake clock, or wait for the event itself. A test that fails now and then is a bug: fix it the same day.
- Never call a real service. Use the fakes: `cli/internal/sys/systest` for the system, each extension's `test/` for its product, and each contract's `fake.ts`.
- A key or token in a test is invented and made at run time, so that a secret scanner finds nothing: `testkey.Of` in Go, `runner/test/invented.ts` in TypeScript.
- Stop what you start: register the clean-up of a server or a file before you use it.

### Recorded output

Some tests compare abox's output with a recorded file (a golden). When your change moves one on purpose, record it again, **read the difference**, and
commit it with the change:

| Recording | Command |
|---|---|
| Go | `cd cli && ABOX_GOLDEN_UPDATE=1 go test -tags aboxtesthooks ./internal/PKG/` |
| The CLI reference of the docs | `cd cli && ABOX_GOLDEN_UPDATE=1 go test ./cmd/abox-docs/` |
| Digests of the extensions | `cd cli && ABOX_GOLDEN_UPDATE=1 go test -tags aboxtesthooks ./internal/ext -run TestFirstPartyDigests` |
| End to end | `ABOX_GOLDEN_UPDATE=1 bash tests/fast.sh e2e:FAMILY` |
| Replays (Docker) | `APPLY=1 scripts/dev/linux-gate/golden-record.sh NAME GROUP` |

## Rules for the code

These rules have tests, and each failure says what to do.

- **No GitHub credential reaches an agent**, and no secret is printed, logged, committed or passed on a command line. A secret goes through standard input.
- **The core names no extension.** `cli/`, `runner/src/`, `web/src/`, `config/` and `systemd/` speak of contracts. `cli/internal/layers/boundary.allow` lists the few exceptions, and it only shrinks.
- **An extension imports only its own folder**, Node's modules, and the types of `abox:ext`. A library of a harness belongs to its extension.
- **A source file has 500 lines at most.** A longer one from before is listed, and may only shrink.
- **A release binary reads no test switch.** Code for tests needs the build tag `aboxtesthooks`.
- **A new dependency needs a reason** in the `ALLOWED_DEPS` file or the list that its test names. Prefer the standard library.

These need judgement:

- Write the least code that does the job. Follow the code around it: its names, its errors, its way to test.
- Export only what another file imports. `cd runner && npx tsx ../scripts/dev/unused-exports.ts` lists the rest, and prints nothing when there are none.
- Every wait and every external command has a time limit, and every input from outside has a size limit.
- A comment gives a reason that the code can't show. It tells no history: Git does.
- abox is in alpha, so a new version may drop old state. Don't write migrations or code for older versions, unless the maintainer asks for it.

## Rules for the words

They hold for help, errors, prompts, the web UI and the docs. [brand/voice.md](brand/voice.md) has the glossary and the tone.

- Write plain, standard English that a newcomer understands at once: British spelling, short sentences, one idea in each, common verbs.
- Say what abox does today. Leave out history, plans, and marketing.
- Use one word for one thing: box, repository, extension, harness, provider. The name is `abox`, in lowercase.
- Write a command in full: `abox secret set`, not "secret set".
- An error says what failed, why if abox knows it, and the one command that fixes it.
- Each fact has one home, and other pages link to it. How to use abox is in `site/`. How it works inside, and why, is in `docs/`.

## Commit and open a pull request

- Use [Conventional Commits](https://www.conventionalcommits.org/): `fix(agentd): a stopped run keeps its branch`. Say what is true after the change. A breaking change takes a `!`.
- Every commit passes its tests on its own, and carries the docs and the recordings that it changes.
- Commit only the files that you mean: `git commit -F MESSAGE_FILE -- PATHS`. Scratch files go in `tmp/`, which Git ignores.
- Never put names of people, machines, addresses or private repositories in a file or a message. `tests/public.test.sh` looks for the usual ones.
- In the pull request, say what changes and why, and list the tests that you ran. Say so if a coding agent wrote it.

Never report a vulnerability in an issue or a pull request: [SECURITY.md](SECURITY.md).

## When something fails

| You see | Do this |
|---|---|
| `TIMEOUT after Ns` | The step hung. Find what it waits for. On a slow computer, `ABOX_BUDGET_SCALE=2` doubles the limits |
| `… differs from its source under contracts/` | `node scripts/dev/kit.mjs` |
| A golden differs | If you meant the change, record it again (above). If not, it has found a bug |
| `rsync: … --chmod` or missing GNU tools on a Mac | The suite needs Linux: run it with `scripts/dev/linux-gate/gate.sh` |
| `the grandchild … survived the timeout` in a container of your own | Nothing there ends orphaned processes. Start it with `docker run --init` |
| `web-dist` or the first box suite is slow | It builds the web UI once. The next run uses that build |
| A file is over 500 lines | Split it by subject. Don't raise the limit |
| A test fails that you did not touch | Run it on `main`. If it fails there too, open an issue with the output |

## The website and the releases

The maintainer publishes both. You can build both.

- **The website and the docs:** `scripts/site.sh preview` builds the two and serves them on `http://127.0.0.1:4343` (`preview PORT` for another port). `bash tests/fast.sh website site publish` checks them.
- **A release:** `scripts/release.sh` builds its files from a clean tree into `dist/release/`. The build is reproducible: build the tag of a release and compare your `SHA256SUMS` with the published one.
