# page-op

A page on abox's page kit, and the model for one: `page.ts` reads the box (`ext.status`, a core read, its answer typed
by the kit's `AboxReads`) and asks the extension's own write op (`note`, with its arg `text`) with a form. It builds
its markup with `abox.ui` and has no helper of its own. `abox ext init --page` writes the same shape.

- `extension.json`: the option `note`, the op `note` (a write that sets the option), and `web.ops`, the two calls the
  page may make: `ext.status` and its own op, `page-op.note`. `"abox": ">=0.44.0"`: the abox versions it works
  with.
- `main.ts`: the entry, `ops.note`.
- `page.ts`: the page, one script: abox writes its `index.html` and strips its types.
- `test/page.test.tsx`: the page's test (vitest with jsdom) on the kit's stub. `test/kit/` holds `stub.js`,
  `stub.d.ts` and the kit's `abox.js` beside it, as `abox ext init --page` writes them. It never ships.

Try it on this machine, with no box:

```sh
abox ext validate examples/page-op
abox ext run examples/page-op op note text=hello
abox ext preview examples/page-op --answers answers.json
```

`ext preview` runs the page's own op for real, as `ext run` does, and answers the box's reads from the answers file
(a JSON object such as `{"ext.status": {"extensions": []}}`). Then on a box you can wipe: `abox ext dev
examples/page-op`.
