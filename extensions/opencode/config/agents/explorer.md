---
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
  - action: list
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
  # the explorer answers a question and changes nothing: no subagent, no web, and neither abox tool
  - action: task
    resource: "*"
    effect: deny
  - action: webfetch
    resource: "*"
    effect: deny
  - action: websearch
    resource: "*"
    effect: deny
  - action: abox_handoff
    resource: "*"
    effect: deny
  - action: abox_ask_people
    resource: "*"
    effect: deny
---
