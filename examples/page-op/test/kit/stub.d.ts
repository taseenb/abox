// The types of the page kit's stub (web/kit/stub.js), for a page's tests.

/** An op's answer in the stub's table: a value, an Error (rejected; its `kind`, "http" unless set), or a function of the args. */
export type StubAnswer = unknown | Error | ((args: Record<string, unknown>) => unknown);

/** A call the page made: `op` and `handoff` with name and args, `poll` with op, `openLink` with url, `copy` with text. */
export interface StubCall {
  call: "op" | "poll" | "handoff" | "openLink" | "copy";
  name?: string;
  args?: Record<string, unknown>;
  op?: string;
  url?: string;
  text?: string;
}

/** installStub's options: the UI's theme, and the operation the page came back with from a hand-off. */
export interface StubOptions {
  /** "light" unless given. */
  theme?: "light" | "dark";
  /** `abox.returned` (16 hex digits), as the page's `?op=` gives it on a box; else the window's own `?op=`. */
  returned?: string;
}

/**
 * Defines `window.abox`: the kit itself, on a broker that answers from `answers`, as the box would. An op it does not
 * declare is refused (kind "refused"); `openLink` resolves `{opened: true}` for a link the box opens and refuses the
 * rest (https only, no user or password); `copy` resolves `{copied: true}` for the text the box copies and refuses the
 * rest (one line of plain text, at most 1000 characters); `poll(id)` refuses any id but `abox.returned`, and answers the table's
 * entry under that id. Returns the calls, in order.
 */
export function installStub(window: Window, answers: Record<string, StubAnswer>, options?: StubOptions): StubCall[];
