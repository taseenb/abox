// The entry: the op note, asked by the page (page.ts, through web.ops) or by the admin (abox ext op page-op note
// text=...). A write: it sets the option note, which abox checks against the op's sets before it keeps it.
import type { Ops } from "abox:ext";

export const ops: Ops = {
  note({ args, options }, ctx) {
    const text = String(args.text ?? "").trim();
    if (!text) throw new Error("a note needs its text. Give it: text=...");
    const was = String(options.note ?? "");
    ctx.log(`note: ${text}`);
    return ctx.answer({ result: { note: text, was }, set: { note: text } });
  },
};
