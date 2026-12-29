// The harness's address in agentd's status (server.url): its provider's socket, found at each read. The harness is
// reached only on agent-harness@1.
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { agentdProviders, harnessSocket, harnessUrl } from "../src/providers.js";
import { providersSay } from "../src/daemon/bound.js";

test("harnessUrl is the harness's socket, empty while none is found", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-svc."));
  try {
    assert.equal(harnessUrl(dir), "");
    mkdirSync(join(dir, "agent-harness-1"));
    writeFileSync(join(dir, "agent-harness-1", "opencode.sock"), "");
    assert.equal(harnessUrl(dir), `unix:${join(dir, "agent-harness-1", "opencode.sock")}`);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the harness's socket is the default's (ABOX_HARNESS), not the first by id; none while it is missing", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-svc."));
  try {
    sock(dir, "agent-harness-1", "claude-code");
    assert.equal(harnessSocket(dir, "opencode"), null);
    sock(dir, "agent-harness-1", "opencode");
    assert.equal(harnessSocket(dir, "opencode"), join(dir, "agent-harness-1", "opencode.sock"));
    assert.equal(harnessSocket(dir, "claude-code"), join(dir, "agent-harness-1", "claude-code.sock"));
    assert.equal(harnessSocket(dir, ""), join(dir, "agent-harness-1", "claude-code.sock"));
    assert.equal(harnessUrl(dir, "opencode"), `unix:${join(dir, "agent-harness-1", "opencode.sock")}`);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

function sock(dir: string, slug: string, id: string): void {
  mkdirSync(join(dir, slug), { recursive: true });
  writeFileSync(join(dir, slug, `${id}.sock`), "");
}

test("what agentd says of its providers names the role and where to add one, whatever its state", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-svc."));
  try {
    assert.deepEqual(providersSay(dir), {
      waiting: "agent-harness@1",
      warnings: [
        "no harness is installed (agent-harness@1), so agentd starts no work. Add one in Configuration > Extensions or with sudo abox ext add ID",
        "no repo host is installed (repo-host@1), so agentd starts no work. Add one in Configuration > Extensions or with sudo abox ext add ID",
      ],
    });
    sock(dir, "agent-harness-1", "opencode");
    sock(dir, "repo-host-1", "github");
    sock(dir, "trigger-1", "github");
    assert.deepEqual(providersSay(dir), {});
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("with several repo hosts agentd binds none, as the CLI refuses them, and says why", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-svc."));
  try {
    sock(dir, "agent-harness-1", "opencode");
    sock(dir, "repo-host-1", "github");
    sock(dir, "repo-host-1", "gitlab");
    const found = agentdProviders(dir);
    assert.equal(found.host, null);
    assert.deepEqual(found.several, ["github", "gitlab"]);
    assert.deepEqual(providersSay(dir), {
      waiting: "repo-host@1",
      warnings: [
        "the sockets of several providers (github, gitlab) are found, and repo-host@1 allows only one, so agentd starts no work. Remove all but one of them with sudo abox ext remove",
      ],
    });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
