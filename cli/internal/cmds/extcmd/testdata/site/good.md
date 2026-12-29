---
title: Good
---

<!-- ext-init: init-plain/extension.json -->

```json title="hello/extension.json"
{
  "format": 1,
  "id": "hello",
  "version": "0.1.0",
  "name": "Hello",
  "description": "What hello gives the box and its agents, in one sentence.",
  "icon": "icon.png",
  "ops": {
    "hello": {
      "summary": "Say hello",
      "args": { "name": { "type": "string", "description": "Who to greet (world when absent)." } }
    }
  }
}
```

```sh
abox ext init hello
```
