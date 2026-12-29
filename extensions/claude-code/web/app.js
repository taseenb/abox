// @ts-check
// The Claude page (In-1 of 0.26): Claude's sign-in, its API key, its models and what runs it. The sign-in
// is never the page's: it shows Claude Code's own answer (harness.signin, masked by the box) and the commands that sign
// in and out on the box's terminal, in copy boxes. It seals an Anthropic API key through the core's provider.login, the
// one write a harness's page may ask for its own subscription provider. It never shows a key or a token.
(() => {
  const ID = "claude-code";
  const PROVIDER = "anthropic";
  const POLICY = "/etc/abox/claude-code/managed-settings.json";
  const TERMS = "https://code.claude.com/docs/en/legal-and-compliance";
  const ui = abox.ui;
  /** @param {string} id */
  const $ = (id) => /** @type {HTMLElement} */ (document.getElementById(id));
  /** @param {unknown} error */
  const message = (error) => (error instanceof Error ? error.message : String(error));
  /** @param {unknown} error */
  const freshLogin = (error) => error instanceof Error && /** @type {{ kind?: unknown }} */ (error).kind === "fresh-login";
  /** A muted line. @param {...(Node | string)} parts */
  const muted = (...parts) => ui.el("p", { className: "muted" }, ...parts);
  /** @param {string} text */
  const code = (text) => ui.el("code", { textContent: text });

  /**
   * What the page reads of Claude Code's `claude auth status` (it prints JSON); null when the answer is not that.
   * @typedef {{ loggedIn: boolean, authMethod?: string, email?: string, orgName?: string, subscriptionType?: string }} ClaudeStatus
   * @param {string} output
   * @returns {ClaudeStatus | null}
   */
  function statusOf(output) {
    const start = output.indexOf("{");
    const end = output.lastIndexOf("}");
    if (start < 0 || end < start) return null;
    try {
      const value = JSON.parse(output.slice(start, end + 1));
      return value !== null && typeof value === "object" && typeof value.loggedIn === "boolean" ? value : null;
    } catch {
      return null;
    }
  }

  /** How the account signed in, in a few words. @param {ClaudeStatus} s */
  function account(s) {
    const parts = [];
    if (typeof s.subscriptionType === "string" && s.subscriptionType !== "") parts.push(`subscription: ${s.subscriptionType}`);
    else if (typeof s.authMethod === "string" && s.authMethod !== "") parts.push(`with ${s.authMethod}`);
    if (typeof s.email === "string" && s.email !== "") parts.push(`as ${s.email}`);
    if (typeof s.orgName === "string" && s.orgName !== "") parts.push(`(${s.orgName})`);
    return parts.join(" ");
  }

  /**
   * The box's answers, each with why it failed.
   * @typedef {{ signin: AboxHarnessSignin | null, signinFailed: unknown, state: AboxHarnessState | null, stateFailed: unknown }} Facts
   */

  /** @param {Facts} f @param {HTMLButtonElement} check */
  function drawSignin(f, check) {
    const body = [];
    if (f.signin === null) {
      body.push(ui.failed(`The box could not read whether Claude is signed in: ${message(f.signinFailed)}`));
    } else {
      const s = statusOf(f.signin.output);
      if (s !== null && s.loggedIn) body.push(ui.el("p", { id: "signin-state" }, ui.status("Signed in", "ok"), " ", account(s)));
      else if (s !== null) body.push(ui.el("p", { id: "signin-state" }, ui.status("Not signed in", "warn")));
      else {
        body.push(ui.el("p", { id: "signin-state" }, ui.status(`Claude Code answered with exit code ${f.signin.exit}`, f.signin.exit === 0 ? "info" : "warn")));
        body.push(ui.el("pre", { className: "answer", textContent: f.signin.output }));
      }
      if (f.signin.sealed !== undefined) {
        body.push(ui.el("p", { className: "alert warn" }, `An Anthropic API key is sealed (${f.signin.sealed}). It wins over a sign-in, so Claude runs on the key. Remove it first to sign in (API key, below).`));
      }
    }
    body.push(muted("To sign in, run this on the box's terminal. Claude Code shows an address to open in your browser, and Anthropic gives you a code to paste back."));
    body.push(ui.command("sudo abox claude login"));
    body.push(muted("To sign out:"));
    body.push(ui.command("sudo abox claude logout"));
    $("signin").replaceChildren(
      ui.section("signin-title", "credential", "Sign-in", ["Claude Code's own sign-in, on your terminal. abox never signs in for you. It reads Claude Code's credentials file only for the date the sign-in ends, and never shows a token."], [check], ...body),
    );
  }

  /** @param {Facts} f */
  function drawKey(f) {
    const sealed = (f.signin !== null && f.signin.sealed !== undefined) || f.state?.credential?.mode === "api-key";
    const said = ui.el("p", { className: "muted", role: "status" });
    const input = ui.el("input", { type: "password", id: "anthropic-key", name: "key", autocomplete: "off", spellcheck: false });
    const seal = ui.el("button", { type: "submit", className: "sm", textContent: sealed ? "Replace the key" : "Seal the key" });
    const form = ui.el("form", { className: "surface key-form" }, ui.el("label", { htmlFor: "anthropic-key", textContent: "Anthropic API key" }), input, seal, said);
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      const key = input.value.trim();
      input.value = "";
      if (key === "") {
        said.textContent = "Paste a key first.";
        return;
      }
      seal.disabled = true;
      said.textContent = "Sealing and testing the key…";
      try {
        const done = await abox.op("provider.login", { id: PROVIDER, key, test: true });
        const test = done.probe !== undefined && done.probe.ok === false ? ` Its test failed: ${done.probe.verdict}.` : "";
        const applied = done.applied ? "" : " The box's configuration is not applied yet: sudo abox config sync applies it.";
        said.textContent = `Sealed. It wins over a sign-in.${test}${applied}`;
        void load();
      } catch (error) {
        said.textContent = freshLogin(error)
          ? "abox asks for a login of the last 10 minutes to seal a key. Open a fresh link (abox web), then paste the key again."
          : `Not sealed: ${message(error)}`;
      } finally {
        seal.disabled = false;
      }
    });
    const state = sealed ? ui.status("A key is sealed", "ok") : ui.status("No key sealed", "");
    const body = [ui.el("p", {}, state), form];
    if (sealed) body.push(muted("To remove it, so that Claude runs on a sign-in: Providers, or"), ui.command(`sudo abox provider logout ${PROVIDER}`));
    $("key").replaceChildren(
      ui.section("key-title", "secret", "API key", ["Your own Anthropic API key, sealed by abox. Only Claude's service holds it, and Anthropic bills it to you."], [], ...body),
    );
  }

  /** @type {Record<string, [string, "ok" | "warn" | ""]>} */
  const KEYS = { sealed: ["key sealed", "ok"], "sign-in": ["sign-in", "ok"], missing: ["no key", "warn"] };

  /** @param {Facts} f */
  function drawModels(f) {
    const body = [];
    if (f.state === null) body.push(ui.failed(`The box could not read Claude's models: ${message(f.stateFailed)}`));
    else if (f.state.models.length === 0) body.push(ui.el("p", {}, ui.status("No model yet: Claude runs nothing", "warn")));
    else {
      const list = ui.el("ul", { className: "list" });
      list.setAttribute("aria-label", "Claude's models");
      for (const m of f.state.models) {
        const key = m.key !== undefined ? KEYS[m.key] : undefined;
        const ref = m.uses_default ? "the default's" : `${m.ref ?? ""}${m.variant ? ` (${m.variant})` : ""}`;
        list.append(ui.row(m.role, ref, key !== undefined ? ui.status(key[0], key[1]) : null));
      }
      body.push(list);
    }
    $("models").replaceChildren(
      ui.section("models-title", "model", "Models", ["Change them in Models, or with ", code(`abox model set --harness ${ID}`), "."], [], ...body),
    );
  }

  /** @param {Facts} f */
  function drawRuns(f) {
    const dl = ui.el("dl", { className: "dl" });
    /** @param {string} label @param {...(Node | string | null)} value */
    const pair = (label, ...value) => dl.append(ui.el("div", {}, ui.el("dt", { textContent: label }), ui.el("dd", {}, ...value)));
    if (f.state === null) {
      $("runs").replaceChildren(ui.section("runs-title", "harness", "What runs", [], [], ui.failed(`The box could not read what runs Claude: ${message(f.stateFailed)}`)));
      return;
    }
    const s = f.state;
    pair("Extension", s.version);
    for (const pin of s.pins) {
      const state = pin.installed === "" ? ui.status("not installed", "warn") : pin.pinned ? ui.status("pinned, checksummed", "ok") : ui.status(`${pin.installed}, not the pin`, "warn");
      pair(pin.name, `${pin.version} `, state);
    }
    pair("Managed policy", code(POLICY), " (root's; abox doctor checks it)");
    pair("Service", s.service.state === "idle" ? "idle (starts on use)" : s.service.state);
    pair("Plugins", s.plugins.length > 0 ? s.plugins.join(", ") : "none");
    pair("MCP servers", s.mcp_servers.length > 0 ? s.mcp_servers.join(", ") : "none");
    $("runs").replaceChildren(
      ui.section("runs-title", "harness", "What runs", ["Claude Code and the Agent SDK, pinned by the release and checked against their integrity; never updated by themselves."], [], dl),
    );
  }

  function drawTerms() {
    const link = ui.button("Anthropic's terms for Claude Code", () => void abox.openLink(TERMS));
    $("terms").replaceChildren(
      ui.section("terms-title", "info", "Terms", [], [link],
        muted("A Claude subscription is for one person's own use, under Anthropic's terms. abox runs Claude Code unmodified, and its sign-in completes through Anthropic's own flow on your terminal: abox never stores, shows or relays its credentials.")),
    );
  }

  const check = ui.button("Check again", () => void load());

  async function load() {
    check.disabled = true;
    check.textContent = "Checking…";
    const [signin, status] = await Promise.allSettled([abox.op("harness.signin", { id: ID }), abox.op("harness.status", { id: ID })]);
    /** @type {Facts} */
    const f = { signin: null, signinFailed: null, state: null, stateFailed: null };
    if (signin.status === "fulfilled") f.signin = signin.value;
    else f.signinFailed = signin.reason;
    if (status.status === "fulfilled") {
      f.state = status.value.harnesses.find((h) => h.id === ID) ?? null;
      if (f.state === null) f.stateFailed = "Claude is not installed";
    } else f.stateFailed = status.reason;
    check.disabled = false;
    check.textContent = "Check again";
    drawSignin(f, check);
    drawKey(f);
    drawModels(f);
    drawRuns(f);
  }

  drawTerms();
  $("signin").replaceChildren(muted("Asking the box whether Claude is signed in…"));
  void load();
})();
