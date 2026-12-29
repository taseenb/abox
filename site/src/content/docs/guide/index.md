---
title: Extensions guide
description: "Write an abox extension: the model, abox ext init, services, contracts, operations, pages, secrets, data, checks, testing and publishing."
sidebar:
  order: 0
---

An extension is a folder that gives a box and its agents something more. Its manifest, `extension.json`, declares all of it. abox installs each piece, writes the units, records what it did, and removes it cleanly. abox runs no install or removal script of yours: it does each step from the manifest. Your code runs as root only where the manifest says so (a root service, a check, a data hook), in abox's sandbox. A removal runs the backup hook once, for a final backup. `abox ext purge` of an installed extension removes it first, so the hook runs then too, and the purge deletes that backup with the data. There is one privilege model. What a manifest declares sets its risk level, and the admin sees that level before anything runs.

This guide is for an extension's author. Each page has one small manifest you can copy. The [tutorial](/docs/tutorial/) builds one extension from zero.

**Prerequisites:** none to read the guide. To try a step on a box, you need a box that you can wipe ([Install a box](/docs/installation/install-a-box/)).

## The pages

1. [The extension model](/docs/guide/model/): the folder, the id, and the risk levels.
2. [Start with abox ext init](/docs/guide/ext-init/): a folder that already passes validation.
3. [Services](/docs/guide/services/): programs abox runs for the extension.
4. [Contracts](/docs/guide/contracts/): serve the core as a trigger source or a repo host (the harness contract is abox's own).
5. [Admin operations](/docs/guide/admin-operations/): what an admin may ask of the extension.
6. [Pages](/docs/guide/pages/): a page in the web UI's Settings.
7. [Secrets](/docs/guide/secrets/): credentials the extension owns.
8. [Data and backups](/docs/guide/data/): folders that stay, and the backup hooks.
9. [Checks and health](/docs/guide/checks/): what the doctor verifies.
10. [Testing](/docs/guide/testing/): validate, add, update and remove on a box you can wipe.
11. [Publishing](/docs/guide/publishing/): a git repository and a tag.

Every key of the manifest is in [extension.json, key by key](/docs/reference/manifest/). Every `abox ext` command is in [abox ext](/docs/reference/cli/ext/). The guide does not show every key. The manifest reference also covers the agents' `PATH` and variables, MCP servers, harness plugins, models and downloads.

**Next:** [The extension model](/docs/guide/model/)
