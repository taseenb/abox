---
title: The GitHub App or a token
description: "How the box authenticates to GitHub: its own GitHub App (the default) or a personal access token, and how to switch."
sidebar:
  order: 4
---

The box talks to GitHub through the `github` extension. It can use a GitHub App of its own, which is the default, or a personal access token.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)) and a GitHub repository, or an organisation, that you can install an App on.

## Which one

The extension's option `auth` is `app` unless you set it to `token`.

- **App (default).** Its work appears as `<app>[bot]`, so you can approve its pull requests. It reaches only the repositories it is installed on, and its tokens last an hour for each repository.
- **Token.** A classic personal access token with the `repo` scope, or a fine-grained one. A fine-grained token fails with a 404 on repositories where you are an outside collaborator. abox checks either kind of token for each repository, names its kind, and warns about a classic token with scopes beyond `repo` and `workflow`. abox ignores comments from the token's own account, so comment `/abox` from another account. abox does not reply to those comments. The doctor warns `same account` only when the token's account owns one of the box's repositories.

## Connect the box

Run one command on the box, or from your laptop with `-b BOX`:

```sh
sudo abox github setup
abox github setup
```

`abox github` is the command word of the `github` extension, so a box without it does not know it. A box older than your client says so and names `abox upgrade`. The command asks how the box should sign in, and it offers three choices.

- **A new GitHub App (recommended).** It asks who owns the repositories (a user or an organisation) and whether the App may change workflows, then opens the box's web page in your browser on a form with those answers filled in. Say no to the workflows unless you want changes to `.github/workflows` pushed, from your own sessions or by a run. A run's change to those files always [waits for a person's approval](/docs/how-to/control-a-task/#approve-a-security-sensitive-change). You can also add the permission later: give the App **Workflows: read and write** in its settings on GitHub, then accept it on the installation. On a box with no browser, it prints the login link. You press Continue, make the App on GitHub's page, and GitHub sends the key to the box. The key never reaches your laptop's disk. Press Enter in the terminal and it shows the host view. The tunnel stays open: close it with `abox web close`. On the box itself, the setup prints the `sudo abox web --open '...'` command to run.
- **A GitHub App you have.** It shows where GitHub lists the App ID and the private key. It asks for the App ID and the path of the `.pem` (again, if GitHub refuses the key), seals and tests them, and prints the link to install the App.
- **A token.** It prints the link for a classic token (the `repo` scope, and `workflow` if changes to `.github/workflows` should be pushed) or a fine-grained token (Contents, Issues and Pull requests read and write, Metadata read). It asks for the token without showing it (again, if GitHub refuses it), tests it with GitHub, seals it and switches the box to token mode.

The key of an App you have goes from your laptop to the box over ssh on standard input. It is never on a command line and never in the browser. The command checks the file first: an empty key, or a token of two words, is refused before anything runs. At the end it shows what `abox github` shows, tells you to delete the key file and, when the box has no repository, names `abox repos add`. A fresh box adds its first repository unchecked, and `abox doctor` checks it once GitHub is connected.

At the end the setup also offers to add you to the people list, because only a listed person can start a run. On a box that uses a token, give the login of the account you comment from. abox ignores the comments of the token's own account.

`abox github` alone shows the mode, who the box acts as, the credential and one row per repository, each problem with its fix. A box not connected yet prints `GitHub: not connected yet. Run sudo abox github setup.`

## In the web page

```sh
abox web
```

Go to Settings, then GitHub. The **Repositories** table shows the same rows as `abox github`, each problem with its link. A box with no repository asks for the **Owner of the repositories** and whether it is an organisation, and **Create an App** opens GitHub's registration page. Back on the page, choose **Install it on GitHub**. When GitHub rejects the sealed key because the App or its key was deleted, the page offers **Create an App** again. The token form tests the token with GitHub before it replaces the one in use.

## In a script

With no terminal, give the values as flags:

```sh
abox github app --app-id N --key ~/Downloads/KEY.pem
abox github token --token-file ~/token.txt
abox install admin@box.example.com --non-interactive --option github.auth=token --credential github_token=FILE
```

The first two read the file on your laptop. In the install, FILE is a file on the box that holds the token alone. For an App key, use `--credential github_app_key=FILE`, where FILE holds `app_id=N` on the first line, followed by the PEM key. Each command tests the credential with GitHub and seals it only when GitHub accepts it, so a refused token leaves the sealed one in place. `abox auth set github_token` and `github_app_key` are refused for this reason.

## Switch or replace later

```sh
abox ext op github use mode=token
abox ext op github use mode=app
abox github token --token-file PATH
abox github app --app-id N --key KEY.pem
```

`use` tests the credential with GitHub and switches only when GitHub accepts it. A box whose App was deleted needs a new App (`abox github setup`) or a token.

## Check it

```sh
abox github
abox auth test github
abox ext op github app_status
```

`auth test github` tests only the credential in use. On a box not connected yet it prints `github: not connected yet. Run sudo abox github setup` and exits 1, and `abox github` prints `GitHub: not connected yet. Run sudo abox github setup.`. `app_status` lists the App's installations and the repositories they reach.

If you install without a credential, the install still completes. Its last check names `sudo abox github setup`. agentd waits, and `abox status` shows why.

**Next:** [Upgrade, update, uninstall](/docs/installation/upgrade-and-uninstall/)
