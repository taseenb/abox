// Hello's entry. For each declaration of extension.json with no command, abox's runner imports this file and calls
// its export of that name (ops.hello for ops.hello), as the extension's own account, in abox's sandbox, with the box's
// Node: it strips the types, so there is no build. The `import type` is erased too (`abox ext types --for DIR` prints
// the types of this folder's extension.json: Ops, Options).
import type { Ops, Checks, Services } from "abox:ext";
import { statSync, writeFileSync } from "node:fs";

export const ops: Ops = {
  // abox -b BOX ext op hello hello name=you: the result is what it returns; ctx.log writes to the admin's terminal
  hello({ args }, ctx) {
    const name = args.name || "world";
    ctx.log(`saying hello to ${name}`);
    return { greeting: `Hello, ${name}!` };
  },
};

const file = "/run/hello/heartbeat";

// services.heartbeat: abox writes its unit, abox-hello-heartbeat.service, from the manifest: the extension's own
// account (made by systemd, named hello), no network, /run/hello (its runtime folder) its only write. It runs until
// systemd stops it, which aborts ctx.signal.
export const services: Services = {
  async heartbeat(ctx) {
    const beat = () => writeFileSync(file, `${new Date().toISOString()}\n`);
    beat();
    const timer = setInterval(beat, 60_000);
    await new Promise((stopped) => ctx.signal.addEventListener("abort", stopped, { once: true }));
    clearInterval(timer);
  },
};

// checks.heartbeat: `sudo abox doctor` runs it as the hooks run (root, in the sandbox): true passes, a string is the
// failure it shows.
export const checks: Checks = {
  heartbeat() {
    const beat = statSync(file, { throwIfNoEntry: false });
    if (beat === undefined || Date.now() - beat.mtimeMs > 180_000) {
      return `no heartbeat in ${file} for 3 minutes: is the service running? (sudo abox ext status hello)`;
    }
    return true;
  },
};

