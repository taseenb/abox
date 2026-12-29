// @ts-check
// Memory's page: its service and API, its model and that provider's key, its banks, its backup. It asks abox's reads
// only (extension.json's web.ops) and has no operation of its own; none of the answers holds a secret.
/**
 * The reads' answers (cli/internal/ops: exts.go, creds.go, repos.go, backup.go):
 * @typedef {{ name: string, state: string, user?: boolean }} Unit
 * @typedef {{ check: string, ok: boolean, detail?: string }} Health
 * @typedef {{ contract: string, url?: string, socket?: string }} Provide
 * @typedef {{ id: string, installed: boolean, version?: string, status?: string, units?: Unit[], health?: Health, provides?: Provide[] }} ExtStatus
 * @typedef {{ provider?: string, model?: string, base_url?: string, reasoning?: string }} Llm
 * @typedef {{ id: string, name: string, options?: { ports?: { properties?: { ui?: { default?: number } } } }, config?: { llm?: Llm, ports?: { ui?: number } } }} ExtEntry
 * @typedef {{ kind: string, ref: string }} Model
 * @typedef {{ id: string, sealed: boolean, users?: string[] }} Provider
 * @typedef {{ slug: string, entry?: { enabled?: boolean }, deployed: boolean }} Repo
 * @typedef {{ name: string, at: string, age_h: number, parts: string[], problem?: string }} Archive
 * @typedef {{ scheduled: boolean, last: Archive | null }} Backup
 */
(() => {
  const ID = "hindsight";
  /** Memory's part of a whole-box archive. */
  const PART = `ext/${ID}`;
  /** An archive older than this is in the warning colour, as the doctor warns. */
  const STALE_H = 48;
  const UI_PORT = 9999;

  /** @param {string} id */
  const $ = (id) => /** @type {HTMLElement} */ (document.getElementById(id));
  /**
   * @param {string} tag
   * @param {Record<string, unknown>} [props]
   * @param {...(Node | string | null | undefined)} children
   * @returns {any}
   */
  const el = (tag, props = {}, ...children) => {
    const node = Object.assign(document.createElement(tag), props);
    for (const child of children) if (child !== null && child !== undefined) node.append(child);
    return node;
  };
  /** @param {string} kind */
  const icon = (kind) => {
    const node = el("span", { className: "icon" });
    node.dataset.icon = kind;
    return node;
  };
  /** @param {string} text */
  const code = (text) => el("code", { textContent: text });
  /**
   * A state: its tone's icon and its words.
   * @param {string} text
   * @param {"ok" | "warn" | "error" | "info" | "running" | ""} tone
   */
  const status = (text, tone) => el("span", { className: `status ${tone}`.trim() }, icon(tone || "neutral"), text);
  /**
   * A row of a list: its kind's icon, a title, a meta line, a state.
   * @param {string} kind @param {string} title @param {(Node | string)[]} meta @param {HTMLElement | null} state
   */
  const row = (kind, title, meta, state) =>
    el("li", { className: "row" },
      el("span", { className: "lead" }, icon(kind)),
      el("div", { className: "main" }, el("div", { className: "title", textContent: title }), meta.length > 0 ? el("div", { className: "meta" }, ...meta) : null),
      state);
  /** @param {string} label @param {HTMLElement[]} rows */
  const list = (label, rows) => {
    const node = el("ul", { className: "list" }, ...rows);
    node.setAttribute("aria-label", label);
    return node;
  };
  /** Label and value pairs. @param {string} label @param {[string, (Node | string)[]][]} pairs */
  const facts = (label, pairs) => {
    const node = el("dl", { className: "dl" }, ...pairs.map(([dt, dd]) => el("div", {}, el("dt", { textContent: dt }), el("dd", {}, ...dd))));
    node.setAttribute("aria-label", label);
    return node;
  };
  /** @param {unknown} error */
  const message = (error) => (error instanceof Error ? error.message : String(error));
  /** @param {string} where @param {...Node} body */
  const show = (where, ...body) => $(where).replaceChildren(...body);
  /** @param {string} where @param {unknown} error */
  const failed = (where, error) => show(where, el("p", { className: "alert error", textContent: `Could not ask the box: ${message(error)}` }));
  /** @param {number} n @param {string} one */
  const plural = (n, one) => `${n} ${one}${n === 1 ? "" : "s"}`;

  /** A unit's state as a tone. @param {string} state @returns {"ok" | "warn" | "error" | "running" | ""} */
  const unitTone = (state) =>
    state === "active" ? "ok" : state === "failed" ? "error" : ["activating", "deactivating", "reloading"].includes(state) ? "running" : state === "inactive" ? "warn" : "";

  /** @param {ExtStatus} me @param {ExtEntry | undefined} entry */
  function drawService(me, entry) {
    if (!me.installed) {
      show("service", el("p", { className: "empty", textContent: "Memory is not installed: sudo abox ext add hindsight adds it." }));
      $("version").textContent = "";
      return;
    }
    const rows = (me.units || []).map((unit) => row("unit", unit.name, unit.user ? ["the agents' unit"] : [], status(unit.state, unitTone(unit.state))));
    const api = (me.provides || []).find((p) => p.contract.startsWith("memory@"));
    if (api !== undefined || me.health !== undefined) {
      const ok = me.health === undefined || me.health.ok;
      const where = api?.url ?? me.health?.check ?? "";
      const detail = me.health?.detail ? [` · ${me.health.detail}`] : [];
      rows.push(row("health", "API", [code(where), ...detail], me.health === undefined ? null : status(ok ? "answers" : "does not answer", ok ? "ok" : "error")));
    }
    if (entry !== undefined) {
      const port = String(entry.config?.ports?.ui ?? entry.options?.ports?.properties?.ui?.default ?? UI_PORT);
      rows.push(row("page", "Web UI", [
        `Port ${port} on the box, with no access key. From your computer: `,
        code(`ssh -N -L ${port}:127.0.0.1:${port} ADMIN@BOX`),
        `, then http://127.0.0.1:${port}.`,
      ], null));
    }
    const failedApply = me.status === "failed"
      ? el("p", { className: "alert error", textContent: "Memory's last apply failed: sudo abox config sync resumes it." })
      : null;
    show("service", ...(failedApply === null ? [] : [failedApply]), list("Memory's service", rows));
    $("version").textContent = me.version ? `Memory ${me.version}. sudo abox doctor checks its images and its database too.` : "";
  }

  /**
   * Memory's model: its option llm, else the small model, else the default model (a #variant is the harness's: Memory
   * gets the base model); the provider that names Memory as a user settles which.
   * @param {Llm | undefined} llm @param {Model[]} models @param {Provider | undefined} provider
   * @returns {{ ref: string, from: string } | null}
   */
  function memoryModel(llm, models, provider) {
    if (llm?.provider && llm.model) return { ref: `${llm.provider}/${llm.model}`, from: "its own (the option llm)" };
    for (const kind of ["small", "default"]) {
      const model = models.find((m) => m.kind === kind);
      if (model === undefined) continue;
      const ref = model.ref.split("#")[0] ?? model.ref;
      if (provider === undefined || ref.split("/")[0] === provider.id) return { ref, from: `the ${kind} model` };
    }
    return null;
  }

  /** @param {ExtEntry | undefined} entry @param {Model[]} models @param {Provider[]} providers */
  function drawModel(entry, models, providers) {
    const name = entry?.name || "Memory";
    const llm = entry?.config?.llm;
    const provider = providers.find((p) => (p.users || []).includes(name)) ?? providers.find((p) => llm?.provider !== undefined && p.id === llm.provider);
    const model = memoryModel(llm, models, provider);
    /** @type {[string, (Node | string)[]][]} */
    const pairs = [["Model", model === null ? ["none it can use: set its option llm, a small model or a default model"] : [code(model.ref), ` · ${model.from}`]]];
    if (provider !== undefined) {
      pairs.push(["Provider", [code(provider.id)]]);
      pairs.push(["Its key", provider.sealed ? [status("sealed", "ok")] : [status("missing", "error"), " ", code(`sudo abox provider login ${provider.id}`)]]);
    }
    if (llm?.reasoning) pairs.push(["Reasoning", [llm.reasoning]]);
    if (llm?.base_url) pairs.push(["Endpoint", [code(llm.base_url)]]);
    show("model", facts("Memory's model", pairs));
  }

  /** @param {Repo[]} repos */
  function drawBanks(repos) {
    if (repos.length === 0) {
      show("banks", el("p", { className: "empty", textContent: "No repository yet: Memory keeps a bank for each one the agents work on." }));
      return;
    }
    show("banks", list("Memory's banks", repos.map((repo) => {
      const enabled = repo.entry?.enabled !== false;
      const state = !enabled ? status("disabled", "") : repo.deployed ? status("opted in", "ok") : status("after a sync", "warn");
      return row("repository", repo.slug, [], state);
    })));
  }

  /** @param {number} hours */
  const age = (hours) => (hours < 48 ? `${plural(hours, "hour")} ago` : `${plural(Math.floor(hours / 24), "day")} ago`);

  /** @param {Backup} backup */
  function drawBackup(backup) {
    const last = backup.last;
    /** @type {[string, (Node | string)[]][]} */
    const pairs = [["Nightly", [status(backup.scheduled ? "on" : "off", backup.scheduled ? "ok" : "")]]];
    if (last === null) pairs.push(["Last archive", ["none yet"]]);
    else {
      const stale = backup.scheduled && last.age_h > STALE_H;
      const at = new Date(last.at);
      pairs.push(["Last archive", [code(last.name), `, ${isNaN(at.getTime()) ? last.at : at.toLocaleString()} (${age(last.age_h)})`]]);
      if (stale) pairs.push(["Its age", [status("older than 2 days", "warn")]]);
      pairs.push(["Memory's part", last.problem !== undefined
        ? [status("not readable", "warn"), ` ${last.problem}`]
        : last.parts.includes(PART) ? [status("in it", "ok")] : [status("not in it", "warn"), " (the database was not running)"]]);
    }
    show("backup", facts("Memory's backup", pairs));
  }

  /** @param {string} name @param {Record<string, unknown>} [args] */
  const ask = (name, args) => abox.op(name, args);

  function read() {
    for (const where of ["service", "model", "banks", "backup"]) show(where, el("p", { className: "muted", textContent: "Asking the box…" }));
    const extStatus = ask("ext.status", { id: ID });
    const entry = ask("ext.list").then((answer) => /** @type {{ extensions: ExtEntry[] }} */ (answer).extensions.find((x) => x.id === ID));
    const models = ask("model.show");
    const providers = ask("provider.list");
    extStatus.then(
      (answer) => {
        const me = /** @type {{ extensions: ExtStatus[] }} */ (answer).extensions.find((x) => x.id === ID) ?? { id: ID, installed: false };
        entry.then((found) => drawService(me, found), () => drawService(me, undefined));
      },
      (error) => failed("service", error),
    );
    Promise.all([entry, models, providers]).then(
      ([found, shown, listed]) => drawModel(found, /** @type {{ models: Model[] }} */ (shown).models, /** @type {{ providers: Provider[] }} */ (listed).providers),
      (error) => failed("model", error),
    );
    ask("repos.list").then(
      (answer) => drawBanks(/** @type {{ repos: Repo[] }} */ (answer).repos),
      (error) => failed("banks", error),
    );
    ask("backup.status").then(
      (answer) => drawBackup(/** @type {Backup} */ (answer)),
      (error) => failed("backup", error),
    );
  }

  $("again").addEventListener("click", read);
  read();
})();
