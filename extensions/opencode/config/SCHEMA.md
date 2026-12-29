# Pinned OpenCode v2 configuration schema

`opencode.schema.json` is the upstream schema served at
<https://opencode.ai/config.json>, vendored so `abox config sync` can validate
the managed config offline and without a model key.

- Upstream: <https://opencode.ai/config.json>
- Retrieved: 2026-11-23
- OpenCode: 2.4.1 (the pinned release; additive to 2.4.0's: `experimental.model_speeds` added)
- SHA-256: see `sha256sum extensions/opencode/config/opencode.schema.json`

The schema references `https://models.dev/model-schema.json` only for the
deprecated `small_model` field. abox never emits `small_model` (it renders the
v2-native `agents.title.model`), so the validator removes that one property
before compiling the schema; no network fetch is needed.

`opencode debug config --standalone` is **not** a validator: it exits 0 for
invalid JSON and only lists the config sources.
