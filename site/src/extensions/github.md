## Why and how

This is the box's GitHub. It does two jobs:

- **The trigger source.** A `/abox` comment on an issue or a pull request becomes work, and the replies and labels go back.
- **The repo host.** It gives the core the repository's remote, a git credential for each fetch and push, and the draft pull requests.

It has its own service, `abox-github.service`, and that service alone loads the sealed token or App key. It gives agentd a git token for each fetch and push, which agentd keeps in memory only. In token mode, that is the token itself. The agents get none. It calls GitHub's API directly and does not use `gh`.

## Added by default

The installer adds it once per box. If you remove it, nothing adds it back. Without it agentd waits for `repo-host@1` and starts no work, and `abox status` says so.

```sh
abox ext add github
abox ext remove github
```

## App or token

It authenticates in one of two modes: a GitHub App of the box's own (the default) or a personal access token. To choose the token when you add it:

```sh
abox ext add github --set auth=token
```

[The GitHub App or a token](/docs/installation/github-app-or-token/) explains the difference and how to switch later.

## Who a mention is from

The extension names the author of a `/abox` comment, issue body or review as whoever last edited it, as GitHub records it. When GitHub names no person's account as the editor, the author is `ghost`. So a comment that someone else edited to add `/abox` is that person's request, not the writer's.

The author is the person. abox starts a run only when `github:LOGIN` is on the box's people list. The login is compared without case. The extension reads no trust of its own: it ignores GitHub's owner, member and collaborator roles, and the core decides who may act ([the people list](/docs/how-to/configuration/#the-people-list)).

An edited review is not re-read.

The extension marks a signal `closed` when its issue is closed, or its pull request is closed or merged. It reads that from the issues list that it already reads for each poll, so it makes no new request. abox answers no stranger on a closed thread, and the refusal does not count in the 5 that a pass answers.

## Labels and comments

The extension shows each thread's state as a label on the issue. There are five: `agent:working`, `agent:waiting` (abox waits for your answers, for your yes or no, or for budget), `agent:paused` (a person paused the task), `agent:review` and `agent:blocked`. A queued task shows `agent:working`. A stopped task and a finished task show none. The extension makes the labels in each repository. It does not remove `agent:needs-info`, the label that `agent:waiting` replaced. Delete that one on GitHub, on the repository's Labels page.

abox keeps no status comment. The extension posts each comment once and never edits it. The label shows the task's state, and `/abox status` answers in one line. When a person on the people list opens an issue with no command, the extension tells abox, and abox replies once with a hint. A repository's `"new_thread_hint": false` (or `abox repos set OWNER/REPO --new-thread-hint false`) turns the hint off ([the people list](/docs/how-to/configuration/#the-people-list)). On the threads that abox follows, the extension also sends every plain comment, review comment and review body to abox, except the bot's own. abox reads them only from people on the list ([Talk to a task](/docs/how-to/talk-to-a-task/)). The extension reopens an issue when a person on the list comments `/abox` on it after it closed. It never reopens a pull request.

## Rate-limit windows

GitHub counts requests in a window for each App installation, and for the token. When the requests expected before a window's reset pass half of what it has left, the extension polls less often, and `abox journal` says so.

## Operations and its page

The extension offers these operations: `status`, `test`, `set_token`, `set_app`, `use`, `app_begin`, `app_convert` and `app_status`. List them and run one like this:

```sh
abox ext ops github
abox ext op github app_status
abox auth test github
```

In the web UI its page is Settings, then GitHub, and its **Operations** button runs the operations above from a form.

## Its command and setup

The extension declares the command word `abox github`. `abox github` shows the mode, who the box acts as and each repository (the same as `abox repos host`). `github setup` is the guided setup (`abox ext setup github`): a new GitHub App made through the box's web UI, an App you have, or a token. At its end, the setup offers to add you to the people list. It asks GitHub who you are with its `whoami` read. In token mode, that is the token's user. In App mode, it is the App's owner when the owner is a person. When the owner is an organisation, the setup asks for your login. `github app --app-id N --key PATH` and `github token --token-file FILE` replace a credential from a script. See [The GitHub App or a token](/docs/installation/github-app-or-token/).
