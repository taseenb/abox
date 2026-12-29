// The stub third harness's payload (its manifest: cli/internal/ext/testdata/stubharness): an echo
// agent-harness@1 server, the contract's fake under the stub's own name, on the socket its unit passes it: every
// operation, `ask` among them (its answer names the stub).
//
//   node server.ts SOCKET
import { fakeAgentHarness, serveHarness } from "../../../../contracts/agent-harness@1/fake.ts";

export const HEALTH = { harness: "stubharness", version: "0.0.1", instance: "stub" };
export const ANSWER = "The stub harness answers every question the same way.";

const socket = process.argv[2];
if (socket === undefined || socket === "") {
  process.stderr.write("usage: server.ts SOCKET\n");
  process.exit(2);
}
await serveHarness(socket, fakeAgentHarness({ health: HEALTH, answer: ANSWER }));
process.stdout.write(`listening ${socket}\n`);
