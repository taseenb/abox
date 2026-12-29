---
title: Add, remove and purge an extension
description: "Add an official extension or one from outside, change its options, remove it, or delete its data."
sidebar:
  order: 5
---

Everything beyond the core is an extension. You add, change, remove and purge extensions with `abox ext`. Each change shows you a plan and asks before it applies the change.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)).

## See what there is

```sh
abox ext list
abox ext status ID
```

`abox ext list` shows each extension's id, version, state, origin, risk level (`low`, `elevated` or `root-equivalent`) and what it provides (`PROVIDES`, for example `trigger@1,repo-host@1`, or `-`). The official extensions are described in [Official extensions](/docs/reference/extensions/).

## Update one, or go back

```sh
abox ext update ID
abox ext update --check
abox ext update ID --back
```

`abox ext update ID` updates an extension from outside abox. One added at a version tag moves to the newest tag, and one added at a branch fetches that branch again. The official extensions update with abox itself (`abox update`). `--check` lists newer tags and changes nothing, and `ext list` then shows `installed, 1.3.0 available`. An update keeps the version it replaced until the next time abox applies the configuration, for example with `abox config sync`. If the extension failed, abox keeps it longer. Until then, `--back` puts that version back, with the same diff, plan and consent as an update. abox's own extensions keep no old version: they go back with abox.

When one extension fails in an apply, the others converge and the core applies the configuration. The command exits non-zero and names the failed extension. Run `sudo abox ext status ID` to see why. The web says `The configuration was applied, but extension X failed`, and its extension menu has Back to VERSION, Back up and Restore.

## Add one

```sh
abox ext add ID
abox ext add ID --set KEY=VALUE
```

You see the plan, then `Apply these changes? [Y/n]`. `abox ext list` shows each extension's risk level before you add it. `--set` gives an option, and a dotted key sets a property of an object option. If the extension needs another extension, abox adds that one too. For example, `hindsight`, which is Memory, brings `docker`. Memory also needs a model whose provider has a key on the box. Without one, the plan refuses it and names the `abox provider login` to run.

To change the options of an installed extension later, run:

```sh
abox ext set ID KEY=VALUE
```

abox shows each change, then the plan. `--yes` applies it without asking. `abox ext set ID --unset KEY` gives an option back its default. A required option cannot be unset. With no `KEY=VALUE`, a terminal shows a form of the options. All the `abox ext` commands are listed in [`abox ext`](/docs/reference/cli/ext/).

## Remove it, or purge it

```sh
abox ext remove ID
abox ext purge ID
```

`remove` removes the extension. Its data stay on the box. An extension that backs up its data also gets a final backup in `/var/backups/abox/ID/`. `abox ext status ID` shows what a removed extension kept.

`purge` removes the extension and deletes its data, its final backups in `/var/backups/abox/ID/`, its pulled images and the credentials kept with its data. It asks twice: first to remove the extension, then, with the list of what it deletes, `Delete this data? [y/N]`. If you answer no to the second question, the extension is removed and its data stay. `--yes` answers both. A purge cannot be undone, so first copy any final backup that you may want.

abox refuses to remove an extension while another extension requires it. It also refuses to remove a harness that is the default while another harness is installed (run `abox harness default OTHER` first), one that a repository or a project names, and one that a run or an open session uses. abox does remove `github` while repositories use it, and then the box starts no work.

## Add one from outside abox

An extension from outside abox can come from a folder, a zip, or a public `https://` git URL:

```sh
abox ext add --from ./my-ext
abox ext add --from https://github.com/OWNER/REPO@v1.0.0 --path DIR
abox ext update ID                    # added from a git URL
abox ext update ID --from ./my-ext    # added from a folder or a zip
```

`--path DIR` uses a subfolder of the repository as the extension. The consent is shown on your terminal. An update shows the difference first. A git source at a version tag moves to the newest tag, and one at a branch fetches the branch again. One at a commit stays there until you give `--ref REF`. A folder or a zip is on your machine, so its update always needs `--from`.

With `--yes`, an extension from outside also needs `--digest`, so a script installs only a tree that somebody reviewed. `abox ext update --yes` needs it too. Review the tree, run `abox ext validate PATH` to get its digest, and pass it as `--digest sha256:HEX`. For a git URL, clone the repository at that tag and validate the clone (the folder that `--path` names, if you give one). A `root-equivalent` extension also needs `--allow-root-equivalent`. Outside extensions follow the same rules as the official ones.

**Next:** [Give a repository secrets](/docs/how-to/secrets/)
