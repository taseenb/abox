Transcripts of real runs in OpenCode's own form, reduced to what is read, with invented names. The core's tests read the
same runs as agent-harness@1's messages: `runner/test/fixtures/`.

- `trail/`: `message.list` of the four sessions of one delivered run, one file each.
- `review/`: the lead's session of reviewed runs, its subagent calls only. The name says the case. In `background-*` a
  call completes at once with a notice (`state.metadata.sessionID` names the child), and the reply is a later
  `synthetic` message; in the others the call's output is the reply.
