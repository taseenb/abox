---
description: Reviews the uncommitted diff and test results, read-only
mode: subagent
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
  # Re-apply the sensitive read denies after the broad `read *` allow.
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
  # abox's handoff is the lead's: a subagent reports back to it instead
  - action: abox_handoff
    resource: "*"
    effect: deny
  # and so is ask_people: a subagent reports its question to the lead
  - action: abox_ask_people
    resource: "*"
    effect: deny
---
Review strictly.
