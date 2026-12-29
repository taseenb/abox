# Contributing to abox

Thank you for looking. abox is in alpha, has one maintainer, and changes fast. This page says what helps, and [DEVELOPMENT.md](DEVELOPMENT.md) how to do it.

## What helps

- **A bug.** Open an issue with what you did, what you expected and what happened. Add the output of `abox version` and `abox doctor`. Read it first: it can name your repositories and your box.
- **A vulnerability.** Never in an issue. [SECURITY.md](SECURITY.md) says how to report it in private.
- **An idea.** Look at the [roadmap](ROADMAP.md), which also says what is not planned, then open an issue.
- **A small fix,** such as a bug, a wrong sentence in the docs or a missing test: send a pull request.
- **A larger change:** open an issue first and wait for an answer, so that you don't work on something that abox will not take.
- **An extension.** It needs no change here. Write it in a repository of your own: [the guide for authors](https://abox.my/docs/guide/).

## A change in short

```sh
git clone https://github.com/taseenb/abox && cd abox
(cd runner && npm ci) && (cd web && npm ci)
bash tests/select.sh         # after your change: prints the tests it needs, as one command
```

1. One change in each pull request, with its test and its docs.
2. Run the tests that `tests/select.sh` names, and list them in the pull request. None runs on GitHub.
3. The maintainer reads the change, runs the full suite and merges.

You may use a coding agent. Say so in the pull request, and send only what you have read and understood yourself. [AGENTS.md](AGENTS.md) tells the agent what it needs.

When you send a change, you agree that it is under the [Apache License 2.0](LICENSE).
