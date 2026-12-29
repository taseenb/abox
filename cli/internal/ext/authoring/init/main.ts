// __NAME__'s entry. For each declaration of extension.json with no command, abox's runner imports this file and calls
// its export of that name (ops.hello for ops.hello), as the extension's own account, in abox's sandbox, with the box's
// Node: it strips the types, so there is no build. The `import type` is erased too (`abox ext types --for DIR` prints
// the types of this folder's extension.json: Ops, Options).
import type { Ops__TYPES__ } from "abox:ext";__IMPORTS__

export const ops: Ops = {
  // abox -b BOX ext op __ID__ hello name=you: the result is what it returns; ctx.log writes to the admin's terminal
  hello({ args }, ctx) {
    const name = args.name || "world";
    ctx.log(`saying hello to ${name}`);
    return { greeting: `Hello, ${name}!` };
  },
};
__EXPORTS__
