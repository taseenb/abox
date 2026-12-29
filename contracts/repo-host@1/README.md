# repo-host@1

A code host's repositories: where each one is cloned from, a short-lived git credential to fetch or push it, and the
**changes** (GitHub: pull requests) the agents open on it, with their diff and review feedback. The core
never names the host: it asks the remote and a credential before each git network operation, opens a draft change
for a run's branch, and reads a change's state to finish a run.

`binding: single`: a box has one repo host. abox refuses a second provider: `repo-host@1 can have only one provider on
a box, but A and B provide it. Remove one of them first`.

The first-party `github` extension provides it (`extensions/github/src/host/host.ts`, `GitHubHost`), over its own
service's socket; agentd uses it through that socket (`runner/src/contracts-http.ts`). Its types are `types.ts` beside
this page (`RepoHost`, `REPO_HOST_OPERATIONS`, and `HostError` from `contracts/lib/host-error.ts`), the one source of
its shapes, which a provider or a consumer imports as it is (Node's own type stripping runs it) and agentd re-exports
(`runner/src/contracts.ts`). Revision 4; `access` and `account` are its optional operations (`contract.json`'s `optional`).
Revision 2 added `access`' `credential` and `checks`' `about` and `repo`: the core reads the mode from `health`'s
`auth` alone, names the credential in its refusals with `credential`, and shows a row in the host view by its `about`
and `repo` (never by its name). A provider built for revision 1 (`provides.repo-host@1.revision` absent or 1) is
warned of at `abox ext add`, update and the doctor; it still works: its rows print in the doctor as given but the host
view shows none of them, and a refusal says "The box's credential". Revision 3 added `access`' `paths`. A provider
built for revision 2 ignores the question and answers no `paths`, and the core then says nothing about it.
Revision 4 added `account`. Without it, `abox people add` adds nobody of this host.

In the examples `SOCK` is the provider's socket, `/run/abox-svc/repo-host-1/ID.sock`, which systemd holds for it (root's
and the group `abox-repo-host-1`'s, which agentd is in; the agents' account is not). Over a socket the URL's host is
never read: `http://host/…`.

## A host of your own

A repository host is where the box's repositories live and where the agents' changes are opened. Start from the
template, a stub that serves the repositories of `repos.json` and the changes of `changes.json` in its state folder.

```sh
abox ext init ./my-host --provides repo-host@1
(cd my-host && npm test)
abox ext add --from ./my-host --set remote_base=https://git.example.com/
```

```json
"options": { "remote_base": { "type": "string", "format": "http-url", "default": "https://git.example.com/",
  "description": "The git server's https:// URL: a repository's remote is SLUG.git after it." } },
"services": { "host": { "run": ["{{node}}", "{{ext.dir}}/services/host.ts", "{{provides.repo-host@1}}", "/var/lib/my-host", "{{options.remote_base}}"] } },
"provides": { "repo-host@1": { "service": "host", "revision": 4 } },
"data": { "dirs": ["/var/lib/my-host"] }
```

- **A real host serves git over HTTPS.** agentd clones, fetches and pushes only an `https://` remote with no user or
  password in it. The stub refuses to start (exit 2) on any other `remote_base`, and on one with a query or a
  fragment. Its credential is a placeholder. A real host answers a short-lived token for the one operation, and renews
  it when asked with `renew`.
- **It needs the network**: `services.host.network`.
- **Page `changes` newest-updated first**, so a read can end at `since` and never at a fixed count.
- Where another host is installed, `abox ext add` of yours is refused: run `sudo abox ext remove ID` first.
- The doctor, `abox auth` and `abox repos` read the same socket as root, and print your `checks` and `repo` answers.

## Ids are never in a path

A repository's slug and a change's id are **opaque** to the core and may hold any character: GitHub's slug is
`owner/name`, its change id `owner/name#N`. A path does not carry a `/` inside one segment (an escaped `/` is read as a
separator by many a router), so every route is a fixed path and every argument travels beside it: a `GET`'s in its query
(escaped as `URLSearchParams` escapes it), a `POST`'s in its JSON body. A `2xx` answer's JSON body is the answer.

## A change

```json
{
  "id": "acme/web#43",
  "url": "https://github.com/acme/web/pull/43",
  "state": "open",
  "head": "agent/issue-42-new-install-command",
  "ready": false,
  "base": "main",
  "merged_at": null,
  "cross_repository": false,
  "number": 43,
  "thread": "acme/web#42",
  "updated_at": "2026-11-24T09:12:03Z"
}
```

`state` is `open`, `closed` or `merged`; `head` is the change's branch. `ready` (not a draft), `base`, `merged_at` and
`cross_repository` (its head is in another repository: a fork's) are there when the host's answer has them. `number` is
the change's number when the host numbers its changes (GitHub: the pull request's; the core's texts write `#43`).
`thread` is the thread the change is the agent's for, when the host can tell (GitHub: the issue its agent branch
`agent/issue-42-…` names); the core also knows its own changes by the branch and the id it recorded for the thread, and
uses `thread` for one it did not record (a merged change whose thread the core no longer holds is still not run again).
`updated_at` is when the change last changed (ISO 8601), when the host knows it: the core's mark for `changes`' `since`.

## Who uses it

agentd uses every operation but `GET /repos`, `GET /repo/files` and `checks`. It asks `GET /repo` only of a host
without `access`. The chassis's own commands (the doctor, `abox auth`, `abox repos`) read as root
(`cli/internal/sys/repohost.go`): health, repos, repo, files, access, remote and checks. They never ask for a
credential. The git gateway runs in agentd's account and asks for repo, access, remote, a credential, the open change of
a branch (`changes`) and a draft (`cli/internal/sys/repohostwrite.go`).

## Errors

A failed operation answers a non-`2xx` with `{"error": TEXT, "kind": KIND}` (and `"retry_after": SECONDS` when the
host knows it, `"hint": TEXT` when the admin has something to do about it), as
[trigger@1](../trigger@1/README.md#errors)'s do: `auth` (401), `rate` (429), `transient` (503), `refused` (403, 404,
409, 422). GitHub's `auth` hint names the command that replaces the refused credential (`GitHub rejected the box's
token. It may have expired or been revoked. Run sudo abox github token to replace it.`). When a draft fails with a
`hint`, the blocked run's reply gives it as its recover text; a failed push with none says `sudo abox auth test HOST`
(HOST the host's provider id).

## Operations

### health

`GET /health`: `200` when the host serves, from what it knows already (no call to the code host): `{"status": "ok",
"auth", "login", "author", "unavailable", "words"?, "protected"?}`; no other field. GitHub's host asks GitHub once who
it acts as, at its first `health`, and keeps the answer. A host with no working credential answers `401` with the kind
`auth` and a `hint`.

| Field | What |
|---|---|
| `auth` | how the host authenticates, one word matching `^[a-z][a-z0-9-]{0,31}$`, shown as given (GitHub: `app`, an App's installation tokens, or `token`, a classic or fine-grained token; another host's: `oauth`, `deploy-key`...) |
| `login` | who it acts as (GitHub: the App's bot, or the token's account) |
| `author` | `{name, email}`: the author of the agents' commits (GitHub: the App's bot, `ID+NAME[bot]@users.noreply.github.com`; for a token, `abox`, `noreply@abox.my`) |
| `unavailable` | `{SLUG: KIND}`: the repositories it cannot serve now, each with its reason (GitHub's App: `not-installed`, `suspended`, `permission-denied`, `moved`, asked again after ten minutes; either mode: `refused`, a repository whose comment streams GitHub refuses, asked again at each poll); `{}` for none |
| `words` | `{change, changes, short?}`: what the host calls a change, in the words the core's replies, the run prompts, the web UI and `abox history` say (GitHub: `pull request`, `pull requests`, `PR`). `short` is for a text with little room (absent: the `change` word). Absent altogether: `change` and `changes` |
| `protected` | the paths, beyond the core's, where the host reads CI or ownership, at most 32 globs (none for GitHub: the core's list holds its paths) |

**A word** is 1 to 32 printable characters with no space at either end and no Markdown metacharacter: none of
`` \ ` * _ { } [ ] < > ( ) # + ! | ~ ``. agentd checks each word it reads: if any word of a provider's `words` is bad, it
drops that provider's `words` whole, logs one warning (`a provider's words are not words abox says; it says the neutral
ones`, once for each provider and answer) and says `change` and `changes` (an event source's, `thread` and `threads`).

**A protected path** is relative to the repository's root (no leading `/`, at most 200 characters), in one dialect, the
core's own: a trailing `/` is a directory and everything under it, `*` matches any characters within one segment, `**`
spans segments, and anything else is matched exactly. The core's list (`CORE_PROTECTED` in `runner/src/run/policy.ts`)
holds the ownership files and the CI files of GitHub, GitLab, Forgejo, Gitea, Woodpecker, CircleCI, Travis CI, Jenkins and
Azure Pipelines. A change that touches a path of that list or of the host's `protected` waits for a person's approval, and
agentd pushes nothing before it ([security](../../docs/security.md#the-agents-account)). A symbolic link the change adds
waits too when it is at one of these paths, at a directory one lies under, anywhere below `.github` or `docs`, or named
`CODEOWNERS`. The run prompts list the paths.

```sh
curl --unix-socket "$SOCK" http://host/health
# {"status":"ok","auth":"app","login":"abox-app[bot]","author":{"name":"abox-app[bot]",
#  "email":"41898282+abox-app[bot]@users.noreply.github.com"},"unavailable":{"acme/old":"not-installed"},
#  "words":{"change":"pull request","changes":"pull requests","short":"PR"}}
```

### repo

`GET /repos`: the repositories the host's credential reaches (the wizard's list), `{"repos": [{"slug",
"default_branch", "can_push", "private"}…], "truncated"?, "notes"?}`: `truncated` true when the listing stopped at its
page limit (GitHub: 500 repositories, or 500 installations), `notes` what it could not list, in words (GitHub's App:
an installation whose repositories it could not list, a suspended one's among them). With a token, GitHub's list holds
only the repositories that the token can push to. With the App, it holds every repository of the App's installations.

`GET /repo?slug=SLUG`: one, `{"slug", "exists", "default_branch", "can_push", "private"?}`. For a repository that does
not exist, `exists` is false, `default_branch` is null and `private` is absent. A host that cannot tell a missing
repository from one it cannot see answers `refused` (GitHub's App does, for a repository it is not installed on).

`GET /repo/files?slug=SLUG&names=A&names=B`: its root and the texts of the root files named (the wizard's inspect),
`{"empty", "root": [{"name", "type"}…], "files": [{"name", "text"}…]}`: `empty` true when it has no commit yet (no
root then); `type` is `file`, `dir`, `symlink` or `submodule`; a text is UTF-8, at most 262144 bytes, and a name
missing from the root, larger or not text is left out of `files`. At most 32 names a call: more is a `refused` (403).

`GET /repo/access?slug=SLUG&change=1`: whether the box can push to the repository and open a change there, who its
credential acts as, the credential's kind and its name, `{"push": {"ok", "why"?}, "change"?: {"ok", "why"?}, "login",
"kind", "credential"}`. `push` is whether the box can push to it. `change` is there only when asked (`change=1`):
whether the box can open a change there. `why` is one sentence, there when `ok` is false, that names the fix (GitHub:
`Install the GitHub App on acme/web at https://github.com/apps/abox-app/installations/new.`). A host that cannot tell
answers `ok` true and `why` `not checked`, so that no run is refused on a guess. `login` is who the credential acts as
(GitHub: the App's bot, or the token's account). `kind` is the credential's kind, one lowercase word in the form of
`health`'s `auth` (`a-z`, `0-9`, `-`; at most 32). GitHub's are `app`, `classic` and `fine-grained`. The core shows it
and never switches on it. `credential` (revision 2) is the credential as a sentence's subject, in the host's words,
1-64 characters on one line (GitHub: `The box's GitHub App` or `The box's token`): the core's refusals start with it
(`The box's token cannot push to acme/web.`, `repos add`'s and a session's `abox push` alike); without it (a
revision-1 provider) they say `The box's credential`. The read has no side effect and answers no credential, so root
may call it. A host may answer it from a cache (GitHub's: a yes for a minute, any other answer for 12 seconds, per
repository and question). `access` is an optional operation of its own (`contract.json`'s `optional`): a host without
it answers `404`, and the caller then reads `repo`'s `can_push`; the check passes it and says `without the optional
access`. So `404` on `access` means only that: a host with the read answers a repository it cannot see with `push.ok`
false and its why (or refuses with `403`), never `404`, because a missing route's `404` may carry a `refused` body too
(GitHub's own server answers an unknown route so) and the two could not be told apart. GitHub asks git's own question
for push (`GET https://github.com/SLUG.git/info/refs?service=git-receive-pack` with the credential, its status only).
It reads pull requests from the App installation's `pull_requests: write`, from a classic token's `repo` scope and
push, and for a fine-grained token from an empty `POST /repos/SLUG/pulls` (a 403 is no, a 422 is yes, and nothing is
created).

`paths` (revision 3) asks one question more: whether the credential can push a change to these files, for a host that
protects some of them. It is the name repeated, as `names` above, each a file's path from the repository's root
(`GET /repo/access?slug=SLUG&paths=PATH&paths=PATH`). The answer then has `"paths": {"ok", "why"?}`, in the form of
`push`, and no `paths` when it was not asked. It is not ok, with `push`'s `why`, when `push` is not. agentd asks it just
before it asks a person to approve a push that changes CI files, so that the question can name the fix. At most 50 paths
a call, each at most 1024 characters: more or longer is a `refused` (403). A host whose credential needs a permission
of its own for some files says so here, and one that cannot tell answers `not checked`, as above
([the access read](../../docs/extensions.md#the-access-read) says which permissions the first-party host asks for).

```sh
curl --unix-socket "$SOCK" http://host/repos
# {"repos":[{"slug":"acme/web","default_branch":"main","can_push":true,"private":false}],"truncated":false}
curl --unix-socket "$SOCK" 'http://host/repo?slug=acme%2Fweb'
# {"slug":"acme/web","exists":true,"default_branch":"main","can_push":true,"private":false}
curl --unix-socket "$SOCK" 'http://host/repo/files?slug=acme%2Fweb&names=package.json&names=Makefile'
# {"empty":false,"root":[{"name":"package.json","type":"file"},{"name":"src","type":"dir"}],
#  "files":[{"name":"package.json","text":"{\"scripts\":{\"test\":\"node --test\"}}\n"}]}
curl --unix-socket "$SOCK" 'http://host/repo/access?slug=acme%2Fweb&change=1'
# {"push":{"ok":false,"why":"Give octobot write access to acme/web on GitHub."},
#  "change":{"ok":false,"why":"Give octobot write access to acme/web on GitHub."},"login":"octobot","kind":"classic",
#  "credential":"The box's token"}
curl --unix-socket "$SOCK" 'http://host/repo/access?slug=acme%2Fweb&paths=.ci%2Fbuild.yml'
# {"push":{"ok":true},"paths":{"ok":false,"why":"Give the token the permission to change CI files."},
#  "login":"octobot","kind":"classic","credential":"The box's token"}
```

### remote

`GET /repo/remote?slug=SLUG`: the URL the repository is cloned, fetched and pushed from, `{"url"}`: an `https://` URL
with no user or password (the core refuses anything else, and asks once per repository).

```sh
curl --unix-socket "$SOCK" 'http://host/repo/remote?slug=acme%2Fweb'
# {"url":"https://github.com/acme/web.git"}
```

### credential

`POST /repo/credential` `{"slug", "use", "renew"?}`: a git credential for one network operation on the repository,
`use` `fetch` or `push`: `{"username", "password", "expires_at"}`. It is short-lived: ask one before each operation,
give it to git through the environment (never an argument), and keep it nowhere. GitHub's is the personal access
token, or an installation token of the App for the repository. With the App, a fetch gets a read token and a push gets
a write token. `expires_at` (ISO 8601) is when the password stops working (GitHub: the App's token, within the hour),
null for one that does not expire (a personal access token): the core keeps the password out of its logs until then
and an hour more (one that does not expire: for as long as it runs).

`"renew": true` says the credential given last for this repository and use was refused (git's authentication failed):
the host drops it and answers a fresh one. A host with none fresher (a personal access token) answers the same one, and
the core does not try git again with it. The refused credential is never sent back. The core renews once per
operation: a second refusal fails it.

```sh
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' -d '{"slug": "acme/web", "use": "fetch"}' \
  http://host/repo/credential
# {"username":"x-access-token","password":"…","expires_at":"2026-11-22T10:00:00Z"}
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' \
  -d '{"slug": "acme/web", "use": "push", "renew": true}' http://host/repo/credential
# {"username":"x-access-token","password":"…","expires_at":"2026-11-22T10:05:00Z"}
```

The core gives git the credential as its helper's environment for that one command (`ABOX_GIT_USERNAME` and
`ABOX_GIT_PASSWORD`), offered to the remote's URL only (`credential.URL.helper`): never an argument, never another
child's. A username or password holding a control character is refused before git runs.

### changes

`GET /changes?slug=SLUG&state=open|all&branch=PREFIX&head=BRANCH&since=TIME`: the repository's changes, `{"changes":
[CHANGE…]}`, every one, never a cut list (GitHub's host without `since` is the exception, below): `state` `open` (the
default) or `all`; `branch` keeps those whose head starts with `PREFIX`, `head` those whose head is `BRANCH` exactly
(an open one at most); `since` (ISO 8601) those updated at or after it. The core's reconcile asks `state=all` from its
mark: the newest `updated_at` it reconciled in the repository, less five minutes (a clock's skew). It keeps the mark
in `state.json`, and a change left for a later pass holds the mark back. Without a mark (a repository's first pass) it
asks for the changes of the last 90 days. A host that cannot tell when a change was updated answers them all (and no
`updated_at`: the core then never has a mark). GitHub's pages the REST list
(`repos/O/R/pulls?sort=updated&direction=desc`, 100 a page) until a page ends before `since`. Without `since` it reads
the 1,000 most recently updated pull requests at most.

```sh
curl --unix-socket "$SOCK" 'http://host/changes?slug=acme%2Fweb&head=agent%2Fissue-42-new-install-command'
# {"changes":[{"id":"acme/web#43","url":"…","state":"open","head":"agent/issue-42-new-install-command",…}]}
```

### draft

`POST /changes` `{"slug", "head", "base", "title", "body"}`: opens a draft change from the pushed branch `head` into
`base`, `body` CommonMark: the change. An open change of the same head already there is answered instead.

```sh
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' \
  -d '{"slug": "acme/web", "head": "agent/issue-42-new-install-command", "base": "main", "title": "…", "body": "…"}' \
  http://host/changes
# {"id":"acme/web#43","url":"https://github.com/acme/web/pull/43","state":"open","head":"agent/issue-42-…","ready":false,
#  "number":43,"thread":"acme/web#42"}
```

### change

`GET /change?id=ID`: the change. `GET /change/diff?id=ID`: its diff, `{"diff"}` (a unified diff).

```sh
curl --unix-socket "$SOCK" 'http://host/change?id=acme%2Fweb%2343'
# {"id":"acme/web#43","url":"…","state":"merged","head":"agent/issue-42-…","merged_at":"2026-11-22T11:00:00Z"}
curl --unix-socket "$SOCK" 'http://host/change/diff?id=acme%2Fweb%2343'
# {"diff":"diff --git a/README.md b/README.md\n…"}
```

### feedback

`GET /change/feedback?id=ID&before=ITEM`: the review thread an item (`trigger@1`'s, an inline review comment) is in,
its comments before it, `{"found", "comments": [{"author", "at", "body"}…]}`, oldest first; `found` false (no
comments) when the host never saw the item on the change (past its page limit, or deleted). GitHub's host answers the
first comment and the latest replies, 6 in all, each cut to 2,000 characters.

```sh
curl --unix-socket "$SOCK" 'http://host/change/feedback?id=acme%2Fweb%2343&before=acme%2Fweb%23inline%3A2511951234'
# {"found":true,"comments":[{"author":"bob","at":"…","body":"this breaks the Windows path"}]}
```

### checks

`GET /checks?repos=A&repos=B&managed=C`: the host's own fresh diagnosis of its credential and of the repositories
named (it asks the code host, so never in `health`), `{"checks": [{"name", "level", "text", "about"?, "repo"?}…]}`,
`level` `ok`, `warn` or `fail`; the core prints the rows as given (the doctor, `abox auth test`). `about` (revision 2)
says what a row is about: `credential` (the credential itself: the host view shows a failing one as refused) or
`access` (the box's access to the repository `repo`, one row per repository the host view lists; one about them all,
such as "not checked: the doctor's time ran out", has no `repo`); a row about neither has no `about`, and the host
view leaves it out. `repos` are the enabled repositories, `managed` every configured one. GitHub's rows are the
doctor's. A token's are `github credential`, `github token expiry`, `github token scopes`, `same account` and `token
reach`. The App's are `github credential`, `github app permissions`, `github app events`, `github app install` and
`installation reach`. Both then have one `github access OWNER/REPO` row for each enabled repository, unless the
credential itself failed. When the code host does not answer or limits the rate, `checks` has no rows: it fails `transient` or `rate`, as every
operation does, because nothing is known about the credential. It answers within 100 seconds (the chassis's client waits 120).

The github extension serves `repos`, `repo`, `files`, `access` and `checks` in both modes, to the chassis (root's
reads; [architecture](../../docs/architecture.md)): with a token it asks GitHub's API with that token. With the App it
mints a token of its own for each read.

```sh
curl --unix-socket "$SOCK" 'http://host/checks?repos=acme%2Fweb&managed=acme%2Fweb&managed=acme%2Fold'
# {"checks":[{"name":"github credential","level":"ok","text":"sealed; classic token accepted (login abox-bot)",
#   "about":"credential"},
#  {"name":"same account","level":"ok","text":"the token's account owns no configured repository"},
#  {"name":"token reach","level":"ok","text":"the token can push only to configured repositories"},
#  {"name":"github access acme/web","level":"ok","text":"can push and open pull requests as abox-bot","about":"access",
#   "repo":"acme/web"}]}
```

### account (optional)

`GET /account?handle=HANDLE`: the account that a person's handle names now, `{"account"}`, the same string as
`trigger@1`'s `person.account`. A handle that is no person's (unknown, a bot's, an organisation's) is refused with 403.
Root asks it when an admin adds a person to a people list.

```sh
curl --unix-socket "$SOCK" 'http://host/account?handle=alice'
# {"account":"583231"}
```

## Risk

Providing `repo-host@1` is `elevated`: it **holds code-host credentials** (the consent's line). No extension can use
it: abox refuses `consumes.repo-host@1`. A user of the socket gets those credentials for each repository, so only
agentd's account is in its group.

## The fake

`node fake.ts SOCKET` serves every operation on the Unix socket `SOCKET` from memory, never GitHub: the repository
`acme/web` (public, its root a `package.json`) with one open change, `acme/web#2` (its `FIXTURE`); a repository it does
not hold does not exist (`repo`) and has no root (`files`) but has a remote and credentials, a change it does not hold is
closed with no head; `changes`' `since` keeps the changes updated at or after it (a draft's `updated_at` is its
clock's now; a seeded change with none is always kept); its `health` is a token's (`token`, `fake`, no repository unavailable, no `words` or `protected`; `seed.health`
changes it, `auth` to any word); `repos`' `truncated` and `notes` are `seed.listing`'s, `checks`' rows `seed.checks` (none by default),
whatever it is asked. Its `access` answers from `seed.access` by repository, else from the repository's `can_push` (push
and change alike, the kind `app` when `seed.health.auth` is `app` and `classic` otherwise, the credential `The box's
fake App` or `The box's token` alike, health's login; a repository it does not hold has no push). `seed.access: false` is
a host without the read: in-process it throws a `refused` error whose `status` is 404. Its `account` is 1001 for each
handle, or `seed.accounts`'. It prints `listening SOCKET` once it
serves and stops on `SIGTERM`. Imported, `fakeRepoHost(seed)` is the same host in-process, one method per route (the
core's unit tests): `calls` and `credentials` (the slug, the use and `renew`, never the password) are what it was
asked. Each credential it gives is a fresh one.

## The check

`node check.ts SOCKET [SLUG]` asks each route once on a provider's socket (the credential twice: once with `renew`;
the changes twice: once with `since`), the argument and the answer's fields this page shows for it (`health`'s each
field, its `auth` any word and its `words` and `protected` when there, and no other field; a credential's
`expires_at`, null or a time; each repository of `repos`, each entry and text of `files`, `access`' verdicts, kind and
`credential`, each row of `checks` with its `about` and `repo` when there (`about` one of `credential` and `access`,
`repo` only on an `access` row); a 404 to `access` is a host without it, and passes; a host with it is asked `access`
again for `abox-check/no-such-repository`, and a 404 there fails): `ok repo-host@1: 11 operations` (for a host without
`access`, `ok repo-host@1: 10 operations, without the optional access`), or the first mismatch and exit 1 (a credential
is never printed). In `SLUG` (default `acme/web`, the fake's) it asks a fetch credential and its renewal and opens a
draft change from the branch `abox-check`: ask the fake, your provider, or a repository you can litter, never one
people work in. A route of `contract.json` it has no question for fails it too: a change to the contract changes
`check.ts`.
