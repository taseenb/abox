// The page in abox's Settings (/settings/x/page-op): one script, so abox writes its index.html (the kit's CSS and JS, a
// <main id="page">, this script as a module) and strips its types when it places it. It asks the box only for what
// extension.json's web.ops declares: the read ext.status (its answer typed by the kit's AboxReads) and the extension's
// own write op page-op.note, with a form. `abox.ui` builds the markup on the kit's classes: no helper of its own.
export {}; // a module: its names are its own

const { el, row, section, status, button, failed } = abox.ui;
const page = document.getElementById("page") as HTMLElement;

/** What a call refused or failed with, as the kit's errors say it (kind: message). */
function said(error: unknown): HTMLElement {
  const e = error as { kind?: string; message?: string };
  return failed(`${e.kind}: ${e.message}`);
}

// The extension on the box: a read (ext.status)
const facts = el("ul", { className: "list" });

async function read(): Promise<void> {
  try {
    const { extensions } = await abox.op("ext.status", { id: "page-op" });
    const me = extensions[0];
    facts.replaceChildren(
      row("Installed", me?.installed ? status(`version ${me.version}`, "ok") : status("not installed", "warn")),
      row("Risk", me?.risk?.level ?? "unknown"),
    );
  } catch (error) {
    facts.replaceChildren(said(error));
  }
}

// The note: the extension's own write op, asked with a form (its arg text)
const text = el("input", { name: "text", placeholder: "A note", maxLength: 200, required: true });
const kept = el("p", { className: "section-footer" });
const form = el("form", {}, el("label", {}, "Note ", text), el("button", { type: "submit", className: "xs", textContent: "Keep it" }));
form.addEventListener("submit", (event) => {
  event.preventDefault();
  void keep();
});

async function keep(): Promise<void> {
  try {
    const answer = await abox.op<{ note: string; was: string }>("page-op.note", { text: text.value });
    kept.textContent = answer.was ? `Kept "${answer.note}" (it was "${answer.was}").` : `Kept "${answer.note}".`;
  } catch (error) {
    kept.replaceChildren(said(error));
  }
}

// Settings shows the extension's name above the page: the page starts with its first section
page.append(
  section("box-title", "extension", "On the box", ["What ext.status says of this extension."],
    [button("Read again", () => void read())], facts),
  section("note-title", "editor", "Note", ["Asks the extension's own op, page-op.note, a write."], [], form, kept),
);
void read();
