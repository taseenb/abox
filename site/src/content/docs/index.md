---
title: Give your agents a box.
tableOfContents: false
description: "abox brings the coding agents you already use, Claude or OpenCode, to any computer or VM running Ubuntu or Debian, in two modes: autonomous mode and direct mode (aka vibe coding)."
---

abox brings the harness you already use, Claude or OpenCode, to any computer or VM running Ubuntu or Debian that you can
reach over SSH. It has two modes. In autonomous mode, you comment `/abox` on a GitHub issue, and the harness works on it until
there is a draft pull request. In direct mode (aka vibe coding), you open the same harness on the box and drive it yourself, in
your terminal. Use one, or both at once. abox has no harness of its own. In both modes, the harness never sees your project's
secrets.

![A box with a lane for each run. In each lane is the code of one repository, at the agent that works on it. One run waits and one is blocked. Issues come in from GitHub on one side, and draft pull requests go out to it on the other. A person's session is apart from the lanes.](/docs/art/box-light.svg)

- New here? Start with [Get started](/docs/get-started/), then [A box in 10 minutes](/docs/get-started/first-box/).
- Want to hand over an issue? Read [Start a task](/docs/how-to/run-an-agent/).
- Want to drive the harness yourself? Read [Work in direct mode](/docs/how-to/sessions/).
- Want the words first? Read [Concepts](/docs/get-started/concepts/).
- Want to know what the agents and your sessions can reach? Read [Security](/docs/security/).

abox never merges. A person merges every pull request.
