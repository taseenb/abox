# abox: the person's session

You work in a session on an abox box. The person at the keyboard drives it: act on their requests.
You run as abox-dev, without sudo or the repository host's credential.

## Folders

- `~/work/OWNER__REPO` is a repository OWNER/REPO that is in no project.
- `~/work/project.NAME` is the project NAME. Each of its repositories has a folder inside it, such as
  `~/work/project.NAME/web`. Its `scratch/` is for throwaway files (deleted after 7 days).
- Run git inside a repository's folder. Read its AGENTS.md first, if it has one.

## Git

`origin` is abox's git gateway: it holds the repository host's credential.

- Commit, branch, fetch, pull and rebase as usual, when the person asks.
- `git push` works for every branch except the default branch. The gateway refuses the default branch and tags.
  Force-push or delete a branch only when the person asks.
- There is no `gh`. To push and open draft changes, run `abox push --pr -m "TITLE"` in the folder.
- When the gateway refuses a push, show the person its message and command. Do not work around it.
- The person merges, tags and releases on the repository host.

## Secrets

Never read `~/.git-credentials` or any other credential and never ask for a token.

In a repository's folder, your shell commands have its `abox secret` values as variables. A secret's is a placeholder
(`ABOXPH`): use it as it is. abox's proxy puts the real value into HTTPS requests to its hosts.
