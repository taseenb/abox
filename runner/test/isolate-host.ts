import { tmpdir } from "node:os";
import { join } from "node:path";

/**
 * Import FIRST in any test that renders a cost line or reads the box's files: it keeps the test from reading the host's
 * install. ABOX_EXTENSIONS names a missing extensions' summary, so Memory is off (no "Memory costs are not included"
 * on every cost line, a failure on a box with Memory and a pass on a laptop); a missing manifest directory keeps the
 * daemon an e2e test starts (which inherits ABOX_INSTANCE alone) off the host's summary too; and a missing providers'
 * folder (ABOX_SVC_DIR) finds no provider; ABOX_TEST_BUILD=1 makes an unset ABOX_GITHUB_API an error in the github
 * extension, never the real GitHub. They reach the e2e daemon and the web server through `process.env`.
 */
export const NO_HOST_INSTANCE = join(tmpdir(), "abox-test-no-host-instance", "instance.json");
export const NO_HOST_EXTENSIONS = join(tmpdir(), "abox-test-no-host-instance", "extensions.json");
process.env.ABOX_INSTANCE = NO_HOST_INSTANCE;
process.env.ABOX_EXTENSIONS = NO_HOST_EXTENSIONS;
process.env.ABOX_SVC_DIR = join(tmpdir(), "abox-test-no-host-instance", "svc");
process.env.ABOX_TEST_BUILD = "1";
// a missing control socket: the test build's task ops (`abox admin serve` under web-ops-e2e) never reach
// a box's own agentd (/run/abox-control/socket), so "agentd is not running" on a box as on a laptop
process.env.ABOX_TEST_CONTROL_SOCKET = join(tmpdir(), "abox-test-no-host-instance", "control.sock");
// the test world's box runs OpenCode, the installer's default (the apply renders ABOX_HARNESS into agentd's unit); a
// test of another harness passes its id to parseConfig
process.env.ABOX_HARNESS ??= "opencode";
// OpenCode's client from the runner's devDependency: the box loads its packages.npm pin (extensions/opencode/src/opencode.ts)
process.env.OPENCODE_CLIENT_MODULE ??= join(import.meta.dirname, "..", "node_modules", "@opencode", "client", "dist", "promise", "index.js");
// the release's harnesses' env_prefixes, as the apply renders them into agentd's unit (ABOX_HARNESS_ENV_PREFIXES)
process.env.ABOX_HARNESS_ENV_PREFIXES ??= "ANTHROPIC_,CLAUDE_,OPENCODE_";
// the secrets catalog's keys under them (ABOX_HARNESS_ENV_KEYS)
process.env.ABOX_HARNESS_ENV_KEYS ??= "ANTHROPIC_API_KEY";
