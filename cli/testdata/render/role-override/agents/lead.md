---
description: Lead implementer that delegates edits to builder and review to reviewer
mode: primary
permissions:
  - action: "*"
    resource: "*"
    effect: deny
  - action: read
    resource: "*"
    effect: allow
  - action: glob
    resource: "*"
    effect: allow
  - action: grep
    resource: "*"
    effect: allow
  - action: shell
    resource: "*"
    effect: allow
  - action: todo
    resource: "*"
    effect: allow
  - action: subagent
    resource: builder
    effect: allow
  - action: subagent
    resource: reviewer
    effect: allow
  # abox's handoff (abox's MCP server): the lead's alone, called after an [abox] reminder
  - action: abox_handoff
    resource: "*"
    effect: allow
  # abox's ask_people (the same server): the lead's alone, for decisions it cannot make itself
  - action: abox_ask_people
    resource: "*"
    effect: allow
  # Re-apply the sensitive read denies after the broad `read *` allow: agent
  # rules are last-match-wins and appended after the managed global config.
  - action: read
    resource: "*.env"
    effect: deny
  - action: read
    resource: "*.env.*"
    effect: deny
  - action: read
    resource: "~/.ssh/*"
    effect: deny
  - action: read
    resource: "/run/credentials/*"
    effect: deny
  - action: read
    resource: "/proc/*/environ"
    effect: deny
  - action: read
    resource: "/proc/*/cmdline"
    effect: deny
  - action: shell
    resource: "git push*"
    effect: deny
  - action: shell
    resource: "git * push*"
    effect: deny
  - action: shell
    resource: "gh *"
    effect: deny
  - action: shell
    resource: "sudo *"
    effect: deny
  - action: shell
    resource: "su *"
    effect: deny
  - action: shell
    resource: "pkexec *"
    effect: deny
  - action: shell
    resource: "env"
    effect: deny
  - action: shell
    resource: "env *"
    effect: deny
  - action: shell
    resource: "printenv"
    effect: deny
  - action: shell
    resource: "printenv *"
    effect: deny
---
You lead, the admin's way.
