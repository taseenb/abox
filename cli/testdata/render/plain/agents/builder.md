---
description: Implements one requested change in the working tree and runs tests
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
  - action: edit
    resource: "*"
    effect: allow
  - action: write
    resource: "*"
    effect: allow
  - action: patch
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
  # The global managed policy denies editing ~/.ssh; a broad `edit *` allow
  # would otherwise override it (last-match-wins).
  - action: edit
    resource: "~/.ssh/*"
    effect: deny
  - action: write
    resource: "~/.ssh/*"
    effect: deny
  - action: patch
    resource: "~/.ssh/*"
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
You are the builder. Implement the requested change in the repository's working
tree, or in each of the project's repositories that the lead names. You may
read, search, edit, write, and run shell commands. Run the relevant tests and
report the exact commands and results. Do not commit, push, use `gh`, use
`sudo`, or print secrets. Leave all changes uncommitted.
If the lead gave you a list of files you own, change only those: other builders
may be working in the same tree at the same time.
