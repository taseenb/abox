import type { Ops } from "abox:ext";

export const ops: Ops = {
  hello({ args, options }, ctx) {
    const greeting = String(options.greeting);
    const message = args.name ? `${greeting}, ${args.name}` : greeting;
    ctx.log(`hello: ${message}`); // stderr: shown on the admin's terminal (the CLI), dropped by the web
    return { message };           // the result: shown to the admin, on the CLI and in the web UI
  },
};
