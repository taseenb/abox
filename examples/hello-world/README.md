# hello-world

The tutorial's extension, as it ends: an option (`greeting`), a file that follows it
(`/etc/abox/ext/hello/greeting.conf`) and an admin operation, `hello`, that says the greeting to a name.

- `extension.json`: the manifest.
- `main.ts`: the entry. The operation `hello` is its export `ops.hello`.
- `test/hello.test.ts`: the author's test. It imports `main.ts` and calls `ops.hello` with a context. It never ships.

Try it on this machine, with no box:

```sh
abox ext validate examples/hello-world
abox ext run examples/hello-world op hello name=you
abox ext run examples/hello-world op hello name=you --set greeting=hi
```

Then on a box you can wipe, where abox shows the plan and asks once:

```sh
abox ext dev examples/hello-world
```
