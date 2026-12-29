// __NAME__'s page in abox's Settings (/settings/x/__ID__): one script, so abox writes its index.html (the kit's CSS and
// JS, a <main id="page">, this script as a module) and strips its types when it places it. The kit's global `abox` asks
// the box only for what extension.json's web.ops declares: here the read ext.status (its answer typed by AboxReads) and
// the extension's own op __ID__.hello. `abox.ui` builds the markup on the kit's classes; the page has no cookie, no fetch
// and no helper of its own. Its types: `abox ext types` (abox-ext.d.ts). Its test: test/page.test.tsx, on the kit's stub.
export {}; // a module: its names are its own

const { el, row, section, status, button, failed } = abox.ui;
const page = document.getElementById("page") as HTMLElement;

/** What a call refused or failed with, as the kit's errors say it (kind: message). */
function said(error: unknown): HTMLElement {
  const e = error as { kind?: string; message?: string };
  return failed(`${e.kind}: ${e.message}`);
}

// Units: a read of the box (ext.status)
const units = el("ul", { className: "list" });
const installed = el("p", { className: "section-footer" });

async function read(): Promise<void> {
  try {
    const { extensions } = await abox.op("ext.status", { id: "__ID__" });
    const me = extensions[0];
    units.replaceChildren(
      ...(me?.units ?? []).map((unit) => row(unit.name, status(unit.state, unit.state === "active" ? "ok" : "warn"))),
    );
    installed.textContent = me?.installed ? `__ID__ ${me.version} is installed.` : "__ID__ is not installed.";
  } catch (error) {
    installed.replaceChildren(said(error));
  }
}

// Hello: the extension's own op, asked with a form (its arg name)
const who = el("input", { name: "name", placeholder: "world", maxLength: 64 });
const greeting = el("p", { className: "section-footer" });
const form = el("form", {}, el("label", {}, "Name ", who), el("button", { type: "submit", className: "xs", textContent: "Say hello" }));
form.addEventListener("submit", (event) => {
  event.preventDefault();
  void hello();
});

async function hello(): Promise<void> {
  try {
    const answer = await abox.op<{ greeting: string }>("__ID__.hello", who.value ? { name: who.value } : {});
    greeting.textContent = answer.greeting;
  } catch (error) {
    greeting.replaceChildren(said(error));
  }
}

// Settings shows the extension's name above the page: the page starts with its first section
page.append(
  section("units-title", "unit", "Units", ["The extension __ID__'s units, as the box says them."],
    [button("Read again", () => void read())], units, installed),
  section("hello-title", "ask", "Hello", ["Asks the extension's own op, __ID__.hello."], [], form, greeting),
);
void read();
