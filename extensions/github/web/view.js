// @ts-check
// The GitHub page's view, pure: the ops' answers as rows, states, actions and words (app.js draws it). A classic
// script: it sets the global `githubView`.

/**
 * The ops' answers (extensions/github/src/ops/ops.ts):
 * @typedef {{ ok: boolean, sealed?: boolean, login?: string, scopes?: string[] | null, expires?: string | null, error?: string }} TokenProbe
 * @typedef {{ id: number, account: string, type: string }} AppInstallation
 * @typedef {{ ok: boolean, sealed?: boolean, app_id?: number, slug?: string, name?: string, login?: string, missing?: string[],
 *   installations?: AppInstallation[], error?: string, rejected?: boolean }} AppProbe
 * @typedef {TokenProbe & AppProbe} Probe
 * @typedef {{ mode: "app" | "token", sealed: Record<string, boolean>, token?: TokenProbe, app?: AppProbe, login: string | null }} Status
 * @typedef {{ id: number, account: string, type: string, missing: string[], repos: string[], truncated: boolean }} Installed
 * @typedef {{ app_id: number, slug: string, install_url: string, installations: Installed[], truncated: boolean }} AppStatus
 * @typedef {{ app_id: number, slug: string, owner: string, login: string, install_url: string, mode: string }} AppConverted
 * @typedef {{ text: string, tone: "ok" | "warn" | "error" | "info" | "" }} Badge
 * @typedef {{ id: string, label: string, op?: string, args?: Record<string, unknown> }} Action
 * @typedef {{ id: "token" | "app", title: string, sealed: boolean, status: Badge, actions: Action[], probe?: Probe, note: string }} Row
 * @typedef {{ host: string, title: string, connected: boolean, mode?: string, login?: string,
 *   credential?: { name: string, state: string, why?: string }, repos: { slug: string, level: string, text: string }[], setup?: string }} HostView
 * @typedef {{ slug: string, status: Badge, text: string, link: string | null }} RepoRow
 */

var githubView = (function () {
  "use strict";

  /** `github.set_app`: a PEM of at most 16 KiB. */
  var APP_KEY_MAX_BYTES = 16 * 1024;
  /** Every 15 s for 30 minutes. */
  var INSTALL_POLL_MS = 15000;
  var INSTALL_WINDOW_MS = 30 * 60000;
  var DAY_MS = 86400000;

  /**
   * @param {number} n
   * @param {string} one
   * @param {string} [many]
   */
  function plural(n, one, many) {
    return n + " " + (n === 1 ? one : many || one + "s");
  }

  /** @param {string} text */
  function sentence(text) {
    var trimmed = text.trim();
    if (trimmed === "") return trimmed;
    var first = trimmed.charAt(0).toUpperCase() + trimmed.slice(1);
    return /[.!?]$/.test(first) ? first : first + ".";
  }

  /** @param {string[]} words */
  function and(words) {
    return words.length < 2 ? words.join("") : words.slice(0, -1).join(", ") + " and " + words[words.length - 1];
  }

  /** @param {Status} status */
  function mode(status) {
    var title =
      status.mode === "app"
        ? "The box works on GitHub as a GitHub App"
        : status.mode === "token"
          ? "The box works on GitHub with a token"
          : "The box's GitHub mode is not known";
    return { title: title, login: status.login || null };
  }

  /**
   * A credential's state: in use (sealed, the mode's), sealed, or missing (a warning only when the mode needs it).
   * @param {boolean} sealed
   * @param {boolean} used
   * @returns {Badge}
   */
  function credentialState(sealed, used) {
    if (!sealed) return { text: "missing", tone: used ? "warn" : "" };
    return used ? { text: "in use", tone: "ok" } : { text: "sealed", tone: "" };
  }

  /**
   * The two rows; `tested` holds the probes a Test now answered, which a status in the other mode has none of.
   * @param {Status} status
   * @param {{ token?: TokenProbe, app?: AppProbe }} [tested]
   * @returns {Row[]}
   */
  function rows(status, tested) {
    var probes = tested || {};
    var appMode = status.mode === "app";
    var tokenSealed = status.sealed.github_token === true;
    var appSealed = status.sealed.github_app_key === true;

    /** @type {Action[]} */
    var tokenActions = [];
    if (tokenSealed) tokenActions.push({ id: "test-token", label: "Test now", op: "github.test", args: { which: "token" } });
    tokenActions.push({ id: "set-token", label: tokenSealed ? "Replace" : "Add token" });
    if (appMode && tokenSealed) tokenActions.push({ id: "use-token", label: "Switch to the token" });

    /** @type {Action[]} */
    var appActions = [];
    var appProbe = appSealed ? probes.app || status.app : undefined;
    if (appSealed) appActions.push({ id: "test-app", label: "Test now", op: "github.test", args: { which: "app" } });
    appActions.push({ id: "set-app", label: appSealed ? "Replace key" : "Add App key" });
    // in App mode, a new App only with no sealed key or one GitHub rejects (the App or the key was deleted)
    if (!appMode || !appSealed || keyRejected(appProbe)) appActions.push({ id: "create-app", label: "Create an App" });
    if (!appMode && appSealed) appActions.push({ id: "use-app", label: "Switch to the App" });

    return [
      {
        id: "token",
        title: "Token",
        sealed: tokenSealed,
        status: credentialState(tokenSealed, !appMode),
        actions: tokenActions,
        probe: tokenSealed ? probes.token || status.token : undefined,
        note: tokenSealed ? "" : "No token is sealed.",
      },
      {
        id: "app",
        title: "GitHub App",
        sealed: appSealed,
        status: credentialState(appSealed, appMode),
        actions: appActions,
        probe: appProbe,
        note: appSealed ? "" : "No App key is sealed. An App acts as its own bot account, with short-lived tokens. Create an App makes one from this page.",
      },
    ];
  }

  /**
   * Whether the App's key is bad: GitHub rejected it or it does not read (the op's word), so a new App may replace it.
   * @param {AppProbe | undefined} probe
   */
  function keyRejected(probe) {
    return probe !== undefined && probe.rejected === true;
  }

  /**
   * A probe's words, never a value (a probe holds none).
   * @param {Probe | undefined} probe
   * @param {number} [now]
   * @returns {{ badge: Badge, parts: string[], lines: string[] } | null}
   */
  function probeLine(probe, now) {
    if (probe === undefined) return null;
    /** @type {Badge} */
    var badge = probe.ok ? { text: "passed", tone: "ok" } : { text: "failed", tone: "error" };
    /** @type {string[]} */
    var parts = [];
    if (probe.login !== undefined) parts.push("as " + probe.login);
    if (probe.slug !== undefined) parts.push("App " + probe.slug + (probe.app_id !== undefined ? " (id " + probe.app_id + ")" : ""));
    if (typeof probe.expires === "string") {
      var days = Math.floor((Date.parse(probe.expires) - (now === undefined ? Date.now() : now)) / DAY_MS);
      if (!isNaN(days)) parts.push(days < 0 ? "expired" : "expires in " + plural(days, "day"));
    }
    /** @type {string[]} */
    var lines = [];
    var missing = probe.missing || [];
    if (missing.length > 0) lines.push("Missing permissions: " + missing.join(", ") + ".");
    var installations = probe.installations;
    if (installations !== undefined) {
      lines.push(
        installations.length === 0
          ? "Installed nowhere yet."
          : "Installed on " +
              and(
                installations.map(function (i) {
                  return i.account;
                }),
              ) +
              ".",
      );
    }
    if (probe.error !== undefined && probe.error !== "") lines.push(sentence(probe.error));
    return { badge: badge, parts: parts, lines: lines };
  }

  /** @param {"app" | "token"} to */
  function switchWords(to) {
    var name = to === "app" ? "the GitHub App" : "the token";
    var short = to === "app" ? "the App" : "the token";
    return {
      title: "Work on GitHub with " + name + "?",
      body: "The box tests " + name + " with GitHub first. It switches only when GitHub accepts it, then the github service restarts with it.",
      confirm: "Switch to " + short,
    };
  }

  /**
   * The distinct owners of the configured repositories (`owner/name`), in their order.
   * @param {string[]} slugs
   */
  function ownersOf(slugs) {
    /** @type {string[]} */
    var out = [];
    slugs.forEach(function (slug) {
      var owner = slug.split("/")[0] || "";
      if (
        owner !== "" &&
        !out.some(function (o) {
          return o.toLowerCase() === owner.toLowerCase();
        })
      )
        out.push(owner);
    });
    return out;
  }

  /**
   * The owner the create form starts with: the configured repositories' owner when they share one, else "".
   * @param {string[]} slugs
   */
  function ownerOf(slugs) {
    var owners = ownersOf(slugs);
    return owners.length === 1 ? owners[0] || "" : "";
  }

  /**
   * github.app_begin's arguments from the form's fields: the owner of the repositories (a private App installs only on
   * its owner), as `org` when it is an organisation; an empty name is left out. A problem when no owner is named.
   * @param {{ name: string, owner: string, org: boolean, workflows: boolean }} fields
   * @returns {{ args: Record<string, unknown>, problem: string | null }}
   */
  function beginArgs(fields) {
    /** @type {Record<string, unknown>} */
    var args = {};
    var name = fields.name.trim();
    var owner = fields.owner.trim();
    if (name !== "") args.name = name;
    if (owner !== "") args[fields.org ? "org" : "owner"] = owner;
    args.workflows = fields.workflows;
    if (owner === "") return { args: args, problem: "Name the owner of the repositories. A private App installs only on its owner." };
    return { args: args, problem: null };
  }

  /** @type {Record<string, Badge>} */
  var LEVELS = { ok: { text: "ok", tone: "ok" }, warn: { text: "warning", tone: "warn" }, fail: { text: "failed", tone: "error" } };

  /**
   * repos.host's rows (the rows `abox github` prints, in the provider's words), each with the link its problem names
   * (an App not installed: its install link).
   * @param {HostView} host
   * @returns {RepoRow[]}
   */
  function repoRows(host) {
    return host.repos.map(function (r) {
      var link = r.level === "ok" ? null : (/https:\/\/github\.com\/[^\s)]*[^\s).,;]/.exec(r.text) || [null])[0];
      return { slug: r.slug === "" ? "The rest" : r.slug, status: LEVELS[r.level] || LEVELS.fail, text: sentence(r.text), link: link };
    });
  }

  /**
   * The table's line under its rows, or null: not connected yet (a state, with its fix), the credential GitHub
   * refused, or no repository yet.
   * @param {HostView} host
   * @returns {{ tone: "info" | "error", text: string } | null}
   */
  function hostLine(host) {
    if (!host.connected) return { tone: "info", text: "The box is not connected to GitHub yet. Add a token or create an App above to connect it." };
    if (host.credential !== undefined && host.credential.state === "refused") return { tone: "error", text: sentence(host.credential.why || "GitHub refused the box's credential") };
    if (host.repos.length === 0) return { tone: "info", text: "The box has no repository yet. Run sudo abox repos add OWNER/REPO to add one." };
    return null;
  }

  /** Why a chosen key file is not sent, or null. @param {{ size: number } | null} file */
  function keyProblem(file) {
    if (file === null || file.size === 0) return "Choose the App's private key (a .pem file).";
    if (file.size > APP_KEY_MAX_BYTES) return "That file is larger than an App's private key (16 KiB at most).";
    return null;
  }

  /** @type {Record<string, string>} */
  var INSTALL_WORDS = {
    installed: "installed",
    "not-installed": "not installed yet",
    "permissions-not-accepted": "installed, its permissions not accepted yet",
  };

  /**
   * Where the App is installed, against the configured repositories (github.app_status does not see them), and what
   * comes next: "done" (it reaches every one), "wait".
   * @param {AppStatus} status
   * @param {string[]} slugs
   */
  function installation(status, slugs) {
    var repos = slugs.map(function (slug) {
      var lower = slug.toLowerCase();
      var found = status.installations.find(function (i) {
        return i.repos.some(function (r) {
          return r.toLowerCase() === lower;
        });
      });
      var state = found === undefined ? "not-installed" : found.missing.length > 0 ? "permissions-not-accepted" : "installed";
      /** @type {Badge["tone"]} */
      var tone = state === "installed" ? "ok" : state === "not-installed" ? "" : "warn";
      return { slug: slug, state: state, words: INSTALL_WORDS[state] || state, tone: tone };
    });
    var done =
      repos.length > 0 &&
      repos.every(function (r) {
        return r.state === "installed";
      });
    return { repos: repos, next: done ? "done" : "wait" };
  }

  return Object.freeze({
    APP_KEY_MAX_BYTES: APP_KEY_MAX_BYTES,
    INSTALL_POLL_MS: INSTALL_POLL_MS,
    INSTALL_WINDOW_MS: INSTALL_WINDOW_MS,
    sentence: sentence,
    mode: mode,
    rows: rows,
    probeLine: probeLine,
    switchWords: switchWords,
    ownersOf: ownersOf,
    ownerOf: ownerOf,
    beginArgs: beginArgs,
    keyRejected: keyRejected,
    repoRows: repoRows,
    hostLine: hostLine,
    keyProblem: keyProblem,
    installation: installation,
  });
})();
