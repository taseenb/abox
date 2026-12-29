// @ts-check
// The OpenCode customisations (layer A): the admin's opencode.jsonc, agents, commands and plugins, through abox's
// harness.files_* operations. A write is planned (the diff and its problems), then applied with the plan's digest.
/**
 * The ops' answers (cli/internal/ops/harnessfiles.go):
 * @typedef {{ kind: string, name: string, origin: string, state?: string }} Piece
 * @typedef {{ source: string, deployed: string, pieces: Piece[], problems: string[] }} Pieces
 * @typedef {{ kind: string, name: string, path: string, exists: boolean, text: string, bytes: number }} PieceText
 * @typedef {{ digest: string, plan: { valid?: boolean, problems?: { message: string }[], diff?: string[] } }} Planned
 * @typedef {{ applied: boolean, restarted?: string[] }} Applied
 */
(() => {
  const FILE_KINDS = ["agent", "command", "plugin"];
  const NAME = /^[a-z0-9][a-z0-9-]{0,63}(\.(js|ts))?$/;
  /** @type {Record<string, string>} */
  const TITLES = { agent: "Agents", command: "Commands", mcp: "MCP servers", plugin: "Plugins", skill: "Skills" };
  /** Each kind's icon (the kit's icons.css). @type {Record<string, string>} */
  const ICONS = { agent: "agent", command: "prompt", mcp: "service", plugin: "extension", skill: "skill", config: "config" };
  /** @param {string} id */
  const $ = (id) => /** @type {HTMLElement} */ (document.getElementById(id));
  const { el, icon, status, button, failed, section } = abox.ui;
  /** @param {any} error */
  const message = (error) => (error && error.message) || String(error);
  /** @param {string} text */
  const say = (text) => ($("said").textContent = text);
  /** @param {Applied} result @param {string} what */
  const applied = (result, what) => {
    if (!result.applied) return `${what}, but the box's configuration was not applied: run sudo abox config sync on the box.`;
    const restarted = result.restarted && result.restarted.length > 0 ? ` Restarted: ${result.restarted.join(", ")}.` : "";
    return `${what}.${restarted}`;
  };

  // plan: the op's plan in `into` (what changes, its problems), an Apply button when it is valid; done() after the apply.
  /** @param {HTMLElement} into @param {string} op @param {Record<string, unknown>} args @param {string} what @param {() => unknown} done */
  async function plan(into, op, args, what, done) {
    into.replaceChildren(el("p", { className: "muted", textContent: "Planning…" }));
    try {
      const planned = /** @type {Planned} */ (await abox.op(op, { ...args, step: "plan" }));
      const p = planned.plan || {};
      const lines = p.diff || [];
      const problems = p.problems || [];
      const changes = el("ul", { className: "list" });
      changes.setAttribute("aria-label", "What the plan changes");
      for (const line of lines) changes.append(el("li", { className: "row" }, el("div", { className: "main" }, el("code", { textContent: line }))));
      for (const problem of problems) {
        changes.append(el("li", { className: "row" },
          el("span", { className: "lead" }, icon("error")),
          el("div", { className: "main" }, el("div", { className: "meta", textContent: problem.message }))));
      }
      into.replaceChildren(lines.length + problems.length > 0 ? changes : el("p", { className: "muted", textContent: "The plan changes nothing." }));
      if (p.valid === false) return;
      into.append(el("div", { className: "actions" }, button("Apply", async () => {
        try {
          const result = /** @type {Applied} */ (await abox.op(op, { ...args, step: "apply", digest: planned.digest }));
          into.replaceChildren();
          say(applied(result, what));
          done();
        } catch (error) {
          into.append(failed(message(error)));
        }
      }, "xs primary")));
    } catch (error) {
      into.replaceChildren(failed(message(error)));
    }
  }

  /** @param {string} kind @param {string} name */
  async function edit(kind, name) {
    const label = kind === "config" ? "opencode.jsonc" : `${kind} ${name}`;
    const box = $("editor");
    const reading = (/** @type {Node} */ body) => section("editor-title", "editor", `Opening ${label}`, [], [], body);
    box.replaceChildren(reading(el("p", { className: "muted", textContent: "Reading it…" })));
    /** @type {PieceText} */
    let read;
    try {
      read = /** @type {PieceText} */ (await abox.op("harness.files_read", kind === "config" ? { kind } : { kind, name }));
    } catch (error) {
      box.replaceChildren(reading(failed(`Could not read ${label}: ${message(error)}`)));
      return;
    }
    const area = el("textarea", { id: "editing", value: read.text, spellcheck: false });
    area.setAttribute("aria-label", label);
    const planned = el("div");
    const args = () => ({ kind, ...(kind === "config" ? {} : { name }), text: area.value });
    box.replaceChildren(section("editor-title", "editor", `${read.exists ? "Editing" : "New"} ${label}`,
      [el("code", { textContent: read.path }), read.exists ? "" : " (not there yet: this is its skeleton)"],
      [button("Close", () => box.replaceChildren()),
        button("Plan", () => plan(planned, "harness.files_write", args(), `${label} is written`, () => { box.replaceChildren(); load(); }), "xs primary")],
      area,
      planned));
  }

  /** @param {Piece} piece */
  function row(piece) {
    const yours = piece.origin === "you";
    const origin = yours ? "yours" : piece.origin === "abox" ? "abox" : `extension ${piece.origin}`;
    const item = el("li", { className: "row" },
      el("span", { className: "lead" }, icon(ICONS[piece.kind] || "file")),
      el("div", { className: "main" }, el("div", { className: "title", textContent: piece.name }), el("div", { className: "meta", textContent: origin })));
    if (piece.state) item.append(status(piece.state, piece.state === "applied" ? "ok" : "warn"));
    if (yours && FILE_KINDS.includes(piece.kind) && piece.state !== "not applied (removed)") {
      const planned = el("div", { className: "detail" });
      item.append(el("div", { className: "actions" },
        button("Edit", () => edit(piece.kind, piece.name)),
        button("Remove", () => plan(planned, "harness.files_remove", { kind: piece.kind, name: piece.name }, `The ${piece.kind} ${piece.name} is removed`, load))),
        planned);
    }
    return item;
  }

  async function load() {
    /** @type {Pieces} */
    let view;
    try {
      view = /** @type {Pieces} */ (await abox.op("harness.files_list"));
    } catch (error) {
      $("pieces").replaceChildren(failed(`Could not list the OpenCode customisations: ${message(error)}`));
      return;
    }
    $("source").textContent = view.source;
    $("where").hidden = false;
    const problems = $("problems");
    problems.replaceChildren();
    if (view.problems.length > 0) {
      const list = el("ul");
      for (const line of view.problems) list.append(el("li", { textContent: line }));
      const alert = el("div", { className: "alert error" },
        el("p", { textContent: "Your customisations have problems: config sync refuses them until they are fixed" }), list);
      alert.setAttribute("role", "alert");
      problems.append(alert);
    }
    const sections = [];
    for (const kind of [...new Set(view.pieces.map((p) => p.kind))]) {
      const title = TITLES[kind] || kind;
      const rows = el("ul", { className: "list" });
      rows.setAttribute("aria-label", title);
      for (const piece of view.pieces.filter((p) => p.kind === kind)) rows.append(row(piece));
      sections.push(section(`kind-${kind}`, ICONS[kind] || "file", title, ["abox's, an extension's and yours: only yours are edited here."], [], rows));
    }
    $("pieces").replaceChildren(...sections);
  }

  $("edit-config").addEventListener("click", () => edit("config", ""));
  $("new").addEventListener("submit", (event) => {
    event.preventDefault();
    const form = /** @type {HTMLFormElement} */ (event.target);
    const kind = /** @type {HTMLSelectElement} */ (form.querySelector("select")).value;
    const name = /** @type {HTMLInputElement} */ (form.querySelector("input")).value.trim();
    const problem = $("new-problem");
    if (!NAME.test(name) || (kind !== "plugin" && /\.(js|ts)$/.test(name))) {
      problem.textContent = "A name is lower case: letters, digits and dashes, 64 at most (a plugin's may end in .js or .ts).";
      problem.hidden = false;
      return;
    }
    problem.textContent = "";
    problem.hidden = true;
    edit(kind, name);
  });
  load();
})();
