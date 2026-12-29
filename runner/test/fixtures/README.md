Transcripts of real runs as agent-harness@1's messages, recorded through OpenCode's adapter and reduced to what is read,
with invented names (`transcripts.ts` reads them). OpenCode's own form is in `extensions/opencode/test/fixtures/`; its
tests hold the mapping.

- `trail/`: the four sessions of one delivered run, one file each, and their tree.
- `review/`: the lead's session of reviewed runs, its subagent calls only. The name says the case. In `background-*` a
  call completes at once with a notice, and the reply is a later `<background-result>` message; in the others the
  call's output is the reply.
