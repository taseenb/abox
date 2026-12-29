// abox's page kit on a stub broker, for a page's tests (vitest with jsdom, or any DOM): it runs the kit itself
// (abox.js beside this file, else web/public/kit/abox.js), so `abox.ui` and the errors are the kit's, and answers the
// page's calls as the box would, from a table. Types: stub.d.ts.
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const beside = join(here, "abox.js");
const KIT = readFileSync(existsSync(beside) ? beside : join(here, "..", "public", "kit", "abox.js"), "utf8");

const refused = (message) => Object.assign(new Error(message), { kind: "refused" });

/** Why the box refuses a page's link (the UI's linkOf: https, no user or password, at most 2048 characters), or "". */
function linkRefusal(value) {
  if (typeof value !== "string" || value.length > 2048) return "the link is not a URL";
  let url;
  try {
    url = new URL(value);
  } catch {
    return "the link is not a URL";
  }
  if (url.protocol !== "https:") return "a page can open only https links";
  if (url.username !== "" || url.password !== "") return "a page's link cannot contain a user name or password";
  return "";
}

/** Why the box refuses a page's copy (the UI's copyRefusal: one line of plain text, 1 to 1000 characters), or "". */
function copyRefusal(value) {
  if (typeof value !== "string" || value === "") return "there is no text to copy";
  if (value.length > 1000) return "a page copies at most 1000 characters";
  // eslint-disable-next-line no-control-regex -- the control characters are what it finds
  if (/[\u0000-\u001f\u007f-\u009f\u2028\u2029\u202a-\u202e\u2066-\u2069]/.test(value)) return "a page copies one line of plain text, with no line break or control character";
  return "";
}

/**
 * Defines `window.abox` on a stub broker. `answers` maps an op's name to its answer: a value, an Error (rejected with
 * its `kind`, "http" unless set), or a function called with the args (its result or its throw). An op the table does
 * not declare is refused, as the box refuses an op the manifest does not declare. `openLink` refuses the links the box
 * refuses, `copy` the text the box refuses, and `poll` any operation but `abox.returned` (`options.returned`, else the
 * page's `?op=`), whose answer is the table's under its id. Returns the calls, in order.
 */
export function installStub(window, answers, options = {}) {
  const calls = [];
  let deliver = () => undefined;
  const origin = window.location.origin;
  const answer = (message) => {
    if (message.call === "openLink") {
      const why = linkRefusal(message.url);
      if (why !== "") throw refused(why);
      return { opened: true };
    }
    if (message.call === "copy") {
      const why = copyRefusal(message.text);
      if (why !== "") throw refused(why);
      return { copied: true };
    }
    if (message.call === "poll" && (host.abox.returned === null || message.op !== host.abox.returned)) {
      throw refused("this page can follow only the operation it returned with");
    }
    const name = message.call === "poll" ? message.op : message.name;
    if (!Object.prototype.hasOwnProperty.call(answers, name)) {
      throw refused(`this page may not ask ${name}: its manifest does not declare it`);
    }
    const found = answers[name];
    if (found instanceof Error) throw found;
    return typeof found === "function" ? found(message.args ?? {}) : found;
  };
  const parent = {
    postMessage(message) {
      const { abox: _protocol, id, ...call } = message;
      calls.push(call);
      const reply = (fields) => deliver({ source: parent, origin, data: { abox: "reply", id, ...fields } });
      Promise.resolve()
        .then(() => answer(message))
        .then(
          (result) => reply({ ok: true, result }),
          (error) => reply({ ok: false, error: { kind: error?.kind ?? "http", message: error?.message ?? String(error), status: error?.status } }),
        );
    },
  };
  const host = {
    parent,
    addEventListener: (type, listener) => {
      if (type === "message") deliver = listener;
    },
    matchMedia: () => ({ matches: options.theme === "dark" }),
  };
  const location = options.returned === undefined ? window.location : { origin, search: `?op=${options.returned}` };
  new Function("window", "document", "location", KIT)(host, window.document, location);
  Object.defineProperty(window, "abox", { value: host.abox, configurable: true, writable: true });
  return calls;
}
