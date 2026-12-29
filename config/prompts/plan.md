You are planning the work on an issue. You do not build it in this session. A
person approves the plan first, and then abox builds it phase by phase.

## Issue

```json
{{ISSUE_JSON}}
```

## Decisions

The people's answers to earlier questions on this task. Each answer is their
decision: follow it, and do not ask about it again.

{{DECISIONS}}
{{DIRECTION}}
## How to plan

1. Read the repository. Find the facts yourself: the code, the tests, the
   docs and the history answer them. Never ask the people a fact.
2. Ask the people their choices. These choices are theirs:
   - what is in scope, and what is out of it;
   - a name or an interface a person sees: a command, an option, a file
     format, a public function;
   - where new code goes, when the repository has no convention for it;
   - a trade-off between two valid ways.
3. Ask each of these choices, unless the issue or a decision above settles
   it. Then write in the README the words that settle it.
4. Use the `ask_people` tool. Ask every open choice of a round at once, each
   with the answer you recommend. Read the answers, and ask again until no
   choice is open. This task may ask {{ROUNDS_LEFT}} more rounds.
5. Only with no rounds left, make the open choices yourself. Write
   "decided by abox" beside each one. While rounds are left, never write it.

## The plan

Write the plan in the folder `{{PLAN_DIR}}`. Use this exact name: abox reads
the plan only there.

- `{{PLAN_DIR}}/README.md`: the goal, the decisions, and the phases in order.
  End it with one line `Budget: $N`, where N is your estimate in whole dollars
  for the whole build.
- One file a phase, `{{PLAN_DIR}}/phase-<N>-<name>.md`, with N from 1. Each
  starts with a `# ` title. Each lists its work as checkboxes (`- [ ] ...`),
  each one small enough to check on its own.

Change no other file. Do not delegate the edits: write the plan yourself.
