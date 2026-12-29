---
title: Publishing
description: "Share an extension through a public git repository: tag each version, and an admin adds it from the URL."
sidebar:
  order: 11
---

Publishing an extension is pushing its folder to a public git repository and tagging each version. There is no registry and no upload.

**Prerequisites:** a tested extension ([Testing](/docs/guide/testing/)) and a public git repository.

## Publish a version

Push the folder with `extension.json` at the repository's root, and tag the version. Name each tag after the version: `v1.0.0` (or `1.0.0`). An admin then adds the extension with:

```sh
abox ext add --from https://HOST/OWNER/REPO@v1.0.0
```

The box clones the repository without anything from the admin: no credentials, no hooks, no submodules and no LFS files. The clone is one commit deep, and abox pins the commit it received. The box does not fetch a private repository. Instead, the admin clones it and adds the folder. A zip of the folder works too (`--from ./my-tool.zip`).

## A repository with several extensions

Put each extension in its own folder. The admin gives that folder to the command with `--path`:

```sh
abox ext add --from https://HOST/OWNER/REPO@v1.0.0 --path my-tool
```

The folder is never part of the URL. `abox ext update` uses the same folder.

## Release a change

Raise `version` for each change you publish and tag it. The admin then runs:

```sh
abox ext update my-tool
```

What the update does depends on what the admin added:

- A version tag: abox moves to the newest tag above it. An admin on a release tag never moves to a pre-release tag (`v1.1.0-rc.1`). With no newer tag, abox says that there is nothing to update and fetches nothing.
- A commit: the extension is pinned to it, so there is nothing to update.
- A branch, or a tag that is not a version: abox fetches it again.
- A folder or a zip: the box cannot fetch it again, so the admin gives the new one: `abox ext update my-tool --from ./my-tool`.

`abox ext update my-tool --check` lists newer tags without changing anything. For a git repository, the admin passes `--ref REF` for another branch, tag or commit. To ship a fix, tag a new version. If you move an existing version tag instead, an admin gets it only with `abox ext update ID --ref TAG`. If a version is broken, the admin runs `abox ext update ID --back` to put the previous tree back. abox keeps that tree only until a later apply succeeds, such as the next `abox config sync`. After that, the admin runs `abox ext update ID --ref OLD_TAG`.

If your extension uses a manifest key that a newer abox added, give an `abox` range (`">=X.Y.Z"`) in `extension.json`: a box with an older abox refuses the tree. `abox ext init` writes `"format": 1`. It writes a range (`">=0.44.0"`) only for a page (`--page`) and for a repo-host or trigger provider (`--provides repo-host@1`, `--provides trigger@1`). The manifest's `format` and `abox` keys are in the [manifest reference](/docs/reference/manifest/).

Your tooling files never ship ([the folder](/docs/guide/model/#the-folder) lists them).

Before anything changes, the admin sees the manifest as a diff, each file that changed, any change of risk level, and the plan, including what the update removes. An update removes what the new manifest no longer declares. Data folders stay.

## The examples

abox's repository (`https://github.com/taseenb/abox`) holds three small extensions in `examples/`. Each is a whole extension to copy, validated and tested with every release. `hello-world` is the shape the [tutorial](/docs/tutorial/) builds toward. `page-op` is a page that asks the box and its own operation. `mcp-server` gives the agents an MCP server. The first one's add command is:

```sh
abox ext add --from https://github.com/taseenb/abox@v0.44.0 --path examples/hello-world
```

`@v0.44.0` pins the release. Or clone the repository and run `abox ext add --from examples/hello-world`.

Every flag is in [abox ext](/docs/reference/cli/ext/#abox-ext-add).

**Next:** [The tutorial](/docs/tutorial/)
