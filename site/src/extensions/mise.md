## Why and how

A repository often pins the language runtimes it needs. This extension installs them before the agent starts, with nothing to set in abox's configuration.

It puts a pinned, checksum-verified `mise` binary first on the agents' `PATH`. Then it prepares each repository with `mise install`. It trusts the repositories' own `mise.toml`, and it reads `.nvmrc`, `.python-version`, `.tool-versions` and files like them for node, python, ruby, go, java and bun.

The runtimes are downloaded once into the agents' `~/.local/share/mise` and shared by every repository.

The [repository wizard](/docs/how-to/add-a-repository/) suggests this extension when a repository pins its runtimes.

## Add it

```sh
abox ext add mise
```

## Remove and purge

```sh
abox ext remove mise
abox ext purge mise
```

`remove` keeps the downloaded runtimes. `purge` deletes them. See [Add, remove and purge an extension](/docs/how-to/extensions/).
