# __NAME__

An abox extension, `__ID__`, made by `abox ext init` (abox __VERSION__).

| File | What |
|---|---|
| `extension.json` | the manifest: what the extension installs, places and runs; every key is in [abox's docs](https://abox.my/docs/reference/manifest/) |
| `icon.png` | the extension's icon, required: a PNG of exactly 256 × 256 pixels, at most 64 KiB; this one is a placeholder to replace |
| `main.ts` | the entry: the op `hello` (`abox -b BOX ext op __ID__ hello`), the export each declaration with no command runs |__FILES__

Every file but the icon is text that a person can review. abox refuses any other binary file. `node_modules/`, paths starting
with a dot and your own tooling (`extension.schema.json`, `abox-ext.d.ts`, `tsconfig.json`, `test/`, and
`contracts/*/fake.ts` and `check.ts`) are left out of the extension: they never reach the box. `abox ext init` adds
parts with its flags: `--service` (a service and its check, exports of `main.ts`), `--compose` (a `compose.yaml`: its
unit, images and data folder follow from it), `--page` (a one-script page), `--skill` (a skill for the agents),
`--typecheck` (the files that check the types) and `--provides K` (a service that serves the contract K, and its
tests).

__ABOUT__## Check it

```sh
__CHECK__abox ext validate .            # the extension: ok __ID__ VERSION sha256:…, or one problem a line
```

No box is needed.

__SECTION__## Add it to a box

```sh
abox -b BOX ext add --from .                         # this folder; shows what it does and asks
abox -b BOX ext add --from https://HOST/OWNER/REPO@v0.1.0   # once published: a public repository, a tag per version
```

Try it first on a box you can wipe. The consent shows its risk level. An extension that provides `trigger@1` or
`repo-host@1` is `elevated`, because it can start agent runs or holds code-host credentials. A Compose project or an apt
repository makes it `root-equivalent`, and the consent then asks you to type the extension's id. abox's docs list every
reason (https://abox.my/docs/guide/model/#risk-levels). `sudo abox doctor` on the box checks its units and runs its checks (the
`extension __ID__` lines).

## Update it

Raise `version` in `extension.json`, then:

```sh
abox -b BOX ext update __ID__ --from .               # this folder
abox -b BOX ext update __ID__ --ref v0.2.0           # a git source
```

## Remove it

```sh
abox -b BOX ext remove __ID__    # keeps its data (/var/lib/__ID__…) and a final backup, if it has any data
abox -b BOX ext purge __ID__     # deletes the data, the final backups, the images and the kept credentials
```
