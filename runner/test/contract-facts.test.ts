// the core reads each contract's facts from its contract.json (transport, group, revision, optional), not
// from a list of its own: the providers' slugs (providers.ts) and the optional operations (contracts-http.ts
// `lacksOptional`, daemon/reach.ts) are the registry's.
import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { contractFacts, factsOf, isOptional, REGISTRY, socketSlug } from "../src/contract-facts.js";
import { lacksOptional } from "../src/contracts-http.js";

const CONTRACTS = join(import.meta.dirname, "..", "..", "contracts");

test("every registry contract states its facts: memory@1 on a URL, the others on a socket with their group, revision 1 (repo-host@1: 4, trigger@1 and agent-harness@1: 2); run-state@1 the core's", () => {
  const names = readdirSync(CONTRACTS, { withFileTypes: true }).filter((e) => e.isDirectory() && e.name !== "lib").map((e) => e.name).sort();
  assert.deepEqual([...REGISTRY.keys()].sort(), names, "the runner imports every registry contract");
  assert.deepEqual(names, ["agent-harness@1", "memory@1", "repo-host@1", "run-state@1", "trigger@1"]);
  // run-state@1 alone is the core's (agentd provides it, an extension's service consumes it)
  assert.deepEqual(names.filter((name) => contractFacts(name).provided_by === "core"), ["run-state@1"]);
  for (const name of names) {
    const facts = contractFacts(name);
    // repo-host@1 revision 2: access' credential, checks' about and repo; 3: access' paths; 4: account;
    // trigger@1 revision 2: a person's account;
    // agent-harness@1 revision 2: the optional ask_stream
    assert.equal(facts.revision, ({ "repo-host@1": 4, "trigger@1": 2, "agent-harness@1": 2 } as Record<string, number>)[name] ?? 1, name);
    if (name === "memory@1") {
      assert.deepEqual([facts.transport, facts.group], ["url", undefined]);
      assert.throws(() => socketSlug(name), /memory@1 is served on a URL, not on a socket/);
    } else {
      assert.equal(facts.transport, "socket", name);
      assert.equal(socketSlug(name), name.replace("@", "-"));
    }
  }
  assert.throws(() => contractFacts("trigger@2"), /trigger@2 is not one of abox's contracts/);
});

test("repo-host@1's access and account are its optional operations; lacksOptional is a 404 to an optional operation alone", () => {
  assert.deepEqual(contractFacts("repo-host@1").optional, ["access", "account"]);
  assert.ok(isOptional("repo-host@1", "access"));
  assert.ok(!isOptional("repo-host@1", "repo"));
  // trigger@1's reopen: a chat's source has none
  assert.deepEqual(contractFacts("trigger@1").optional, ["reopen"]);
  const answered = (status: number): Error => Object.defineProperty(new Error("x"), "status", { value: status });
  assert.ok(lacksOptional(answered(404), "repo-host@1", "access"));
  assert.ok(!lacksOptional(answered(404), "repo-host@1", "repo"), "a 404 to a required operation is a refusal");
  assert.ok(!lacksOptional(answered(500), "repo-host@1", "access"));
  assert.ok(!lacksOptional("404", "repo-host@1", "access"));
});

test("a contract.json without its facts is refused, naming the file and the key", () => {
  const ops = { health: [["GET", "/health"]], x: [["GET", "/x"]] };
  const of = (facts: object) => factsOf({ name: "a@1", operations: ops, ...facts }, "a@1/contract.json");
  assert.throws(() => of({ revision: 1 }), /^Error: a@1\/contract.json: transport undefined is not socket or url$/);
  assert.throws(() => of({ transport: "socket", group: "abox-a-1" }), /a@1\/contract.json: revision undefined is not 1 or more/);
  assert.throws(() => of({ transport: "socket", revision: 1 }), /a socket contract's group undefined is not abox-SLUG/);
  assert.throws(() => of({ transport: "url", revision: 2, optional: ["y"] }), /optional \["y"\] is not a list of the contract's operations/);
  assert.deepEqual(of({ transport: "socket", group: "abox-a-1", revision: 2, optional: ["x"] }),
    { name: "a@1", transport: "socket", group: "abox-a-1", revision: 2, optional: ["x"] });
  assert.deepEqual(of({ transport: "url", revision: 1 }), { name: "a@1", transport: "url", revision: 1, optional: [] });
  assert.deepEqual(of({ transport: "socket", group: "abox-a-1", revision: 1, provided_by: "core" }),
    { name: "a@1", transport: "socket", group: "abox-a-1", revision: 1, optional: [], provided_by: "core" });
  assert.throws(() => of({ transport: "socket", group: "abox-a-1", revision: 1, provided_by: "box" }), /provided_by box is not core/);
  assert.throws(() => of({ transport: "url", revision: 1, provided_by: "core" }), /a core contract's transport is socket/);
});
