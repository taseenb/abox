// @ts-check
// The GitHub page: credentials, mode, and a GitHub App made from the browser. It asks the box only through the kit, for
// the operations extension.json's web.ops declares. A classic script, after the kit, view.js and repos.js.

(function () {
  "use strict";
  var view = githubView;

  var h = githubRepos.h;
  var statusEl = githubRepos.statusEl;
  var icon = abox.ui.icon;

  /** @param {string} id */
  function byId(id) {
    var el = document.getElementById(id);
    if (el === null) throw new Error("the page has no #" + id);
    return el;
  }

  /** @param {unknown} error */
  function kindOf(error) {
    return error !== null && typeof error === "object" && "kind" in error ? String(error.kind) : "http";
  }

  /** @param {unknown} error */
  function messageOf(error) {
    return view.sentence(error instanceof Error ? error.message : "the request failed");
  }

  /**
   * An op's answer; its refusal (`{error}`: the op's way to say why, exit 0, nothing sealed or set) rejects.
   * @param {Promise<unknown>} asked
   */
  function answered(asked) {
    return asked.then(function (answer) {
      if (answer !== null && typeof answer === "object" && "error" in answer && typeof answer.error === "string") {
        var e = /** @type {Error & { kind: string }} */ (new Error(answer.error));
        e.kind = "refused";
        throw e;
      }
      return answer;
    });
  }

  /** @param {string} name @param {Record<string, unknown>} [args] */
  function ask(name, args) {
    return answered(abox.op(name, args));
  }

  /** @type {Promise<string[]> | null} */
  var slugs = null;

  /** The configured repositories (`owner/name`), read once: an op does not see the box's configuration. */
  function repos() {
    if (slugs === null) {
      slugs = ask("repos.list").then(
        function (answer) {
          var list = /** @type {{ repos?: { slug?: unknown }[] }} */ (answer).repos || [];
          return list
            .map(function (repo) {
              return typeof repo.slug === "string" ? repo.slug : "";
            })
            .filter(function (slug) {
              return slug !== "";
            });
        },
        function (error) {
          slugs = null;
          throw error;
        },
      );
    }
    return slugs;
  }

  var rowsEl = byId("rows");
  var modeEl = byId("mode");
  var loginEl = byId("login");
  var problemEl = byId("problem");
  var saidEl = byId("said");
  var returnedEl = byId("returned");

  /** @param {string} text */
  function say(text) {
    saidEl.textContent = text;
  }

  // ---- the credentials

  /** @type {Status | null} */
  var status = null;
  /** @type {{ token?: TokenProbe, app?: AppProbe }} */
  var tested = {};

  function read() {
    githubRepos.read();
    return ask("github.status").then(
      function (answer) {
        status = /** @type {Status} */ (answer);
        draw();
      },
      function (error) {
        modeEl.textContent = "Could not read the box's credentials";
        problemEl.replaceChildren(h("strong", { text: "Could not read the box's credentials" }), h("p", { text: messageOf(error) }));
        problemEl.hidden = false;
      },
    );
  }

  function draw() {
    if (status === null) return;
    var mode = view.mode(status);
    modeEl.textContent = mode.title;
    loginEl.replaceChildren.apply(
      loginEl,
      mode.login !== null ? ["Its last probe saw ", h("code", { text: mode.login }), "."] : ["No probe has seen its GitHub login yet: Test now asks GitHub."],
    );
    problemEl.hidden = true;
    rowsEl.hidden = false;
    // a form open under a row is drawn again closed
    openForm = null;
    rowsEl.replaceChildren.apply(
      rowsEl,
      view.rows(status, tested).map(function (row) {
        var titleId = "credential-" + row.id;
        var actions = h(
          "div",
          { class: "actions" },
          row.actions.map(function (action) {
            var button = h("button", { type: "button", class: "xs", text: action.label });
            button.addEventListener("click", function () {
              act(row, action, /** @type {HTMLButtonElement} */ (button));
            });
            return button;
          }),
        );
        return h("li", { class: "row", "data-row": row.id, "aria-labelledby": titleId }, [
          h("span", { class: "lead" }, [icon("credential")]),
          h("div", { class: "main" }, [h("div", { class: "title", id: titleId, text: row.title })].concat(probeLines(row))),
          statusEl(row.status),
          actions,
        ]);
      }),
    );
  }

  /** A row's meta: its note, or its last probe (passed or failed, then what it saw). @param {Row} row */
  function probeLines(row) {
    var probe = view.probeLine(row.probe);
    if (row.note !== "" || probe === null) return [h("div", { class: "meta", text: row.note !== "" ? row.note : "Not tested yet." })];
    return [h("div", { class: "meta" }, [statusEl(probe.badge), probe.parts.length > 0 ? " " + probe.parts.join(" · ") : ""])].concat(
      probe.lines.map(function (line) {
        return h("div", { class: "meta", text: line });
      }),
    );
  }

  /**
   * @param {Row} row
   * @param {Action} action
   * @param {HTMLButtonElement} button
   */
  function act(row, action, button) {
    var li = /** @type {HTMLElement} */ (button.closest("li"));
    switch (action.id) {
      case "test-token":
      case "test-app":
        button.disabled = true;
        button.textContent = "Testing…";
        var kind = /** @type {"token" | "app"} */ (action.id === "test-token" ? "token" : "app");
        ask(/** @type {string} */ (action.op), action.args).then(
          function (answer) {
            var probe = /** @type {Record<string, Probe | undefined>} */ (answer)[kind];
            if (probe !== undefined) tested[kind] = probe;
            say(probe === undefined ? "Tested." : probe.ok ? "Tested: GitHub accepts it." : "Tested: " + view.sentence(probe.error || "it failed"));
            return read();
          },
          function (error) {
            say(messageOf(error));
            return read();
          },
        );
        return;
      case "set-token":
        return open(li, tokenForm(row.sealed));
      case "set-app":
        return open(li, appKeyForm(row.sealed));
      case "create-app":
        return open(li, createAppForm(row.sealed));
      case "use-token":
        return open(li, switchForm("token"));
      case "use-app":
        return open(li, switchForm("app"));
    }
  }

  // ---- forms: one open at a time, under its row

  /** The open form's slot under its row (`.detail`). @type {HTMLElement | null} */
  var openForm = null;

  /** @param {HTMLElement} where @param {HTMLFormElement} form */
  function open(where, form) {
    if (openForm !== null) openForm.remove();
    openForm = h("div", { class: "detail" }, [form]);
    where.append(openForm);
    var first = form.querySelector("input, button[type=submit]");
    if (first instanceof HTMLElement) first.focus();
  }

  function close() {
    if (openForm !== null) openForm.remove();
    openForm = null;
  }

  /**
   * A form that sends one operation: its fields are read and cleared before send runs. A refusal stays in the form
   * (Try again); a session too old for a sensitive operation says how to get a fresh login link.
   * @param {{ title: string, fields: HTMLElement[], about: string[], confirm: string, pending: string,
   *   send: (data: FormData, files: Record<string, File | null>) => Promise<boolean> }} spec
   */
  function form(spec) {
    var problem = h("p", { class: "alert error", role: "alert", hidden: true });
    var submit = /** @type {HTMLButtonElement} */ (h("button", { type: "submit", class: "primary", text: spec.confirm }));
    var cancel = h("button", { type: "button", text: "Cancel" });
    var el = /** @type {HTMLFormElement} */ (
      h(
        "form",
        { "aria-label": spec.title, class: "surface" },
        [h("h3", { text: spec.title })]
          .concat(spec.about.map(function (text) { return h("p", { class: "muted", text: text }); }))
          .concat(spec.fields)
          .concat([problem, h("div", { class: "actions" }, [submit, cancel])]),
      )
    );
    cancel.addEventListener("click", close);
    el.addEventListener("submit", function (event) {
      event.preventDefault();
      var data = new FormData(el);
      /** @type {Record<string, File | null>} */
      var files = {};
      el.querySelectorAll("input[type=file]").forEach(function (input) {
        var chosen = /** @type {HTMLInputElement} */ (input).files;
        files[/** @type {HTMLInputElement} */ (input).name] = chosen !== null && chosen.length > 0 ? chosen[0] || null : null;
      });
      el.reset();
      submit.disabled = true;
      submit.textContent = spec.pending;
      problem.hidden = true;
      spec.send(data, files).then(
        function (done) {
          submit.disabled = false;
          submit.textContent = spec.confirm;
          if (done) close();
        },
        function (error) {
          if (kindOf(error) === "fresh-login") return fresh(el, error);
          submit.disabled = false;
          submit.textContent = "Try again";
          problem.textContent = messageOf(error);
          problem.hidden = false;
        },
      );
    });
    return {
      el: el,
      /** @param {string} text */
      refuse: function (text) {
        submit.disabled = false;
        submit.textContent = spec.confirm;
        problem.textContent = text;
        problem.hidden = false;
      },
    };
  }

  /** @param {HTMLFormElement} el @param {unknown} error */
  function fresh(el, error) {
    var done = h("button", { type: "button", text: "Close" });
    done.addEventListener("click", close);
    el.replaceChildren(
      h("h3", { text: "This needs a fresh login link" }),
      h("p", { text: messageOf(error) }),
      h("p", {}, [
        "For a new link, run ",
        h("code", { text: "abox web" }),
        " on your computer (",
        h("code", { text: "abox -b BOX web" }),
        " with several boxes), or ",
        h("code", { text: "sudo abox web" }),
        " on the box. Open it, then try again.",
      ]),
      h("div", { class: "actions" }, [done]),
    );
  }

  /** @param {string} label @param {Record<string, string | boolean>} props */
  function field(label, props) {
    var id = "f-" + String(props.name);
    return h("div", {}, [h("label", { for: id, text: label }), h("input", Object.assign({ id: id, autocomplete: "off" }, props))]);
  }

  /** @param {boolean} sealed */
  function tokenForm(sealed) {
    return form({
      title: sealed ? "Replace the GitHub token" : "Add a GitHub token",
      about: ["The box tests the new token with GitHub first. It replaces the token in use only when GitHub accepts it.", "Then the github service restarts to read it."],
      fields: [
        field("Token", { name: "token", type: "password", autocomplete: "new-password", spellcheck: "false", required: true }),
        h("p", { class: "muted", text: "A classic token with the repo scope, or a fine-grained one. It is sealed on the box and never shown again." }),
      ],
      confirm: sealed ? "Replace the token" : "Seal the token",
      pending: "Probing and sealing…",
      send: function (data) {
        return ask("github.set_token", { token: String(data.get("token") || "").trim() }).then(function () {
          delete tested.token;
          say("The token is sealed.");
          read();
          return true;
        });
      },
    }).el;
  }

  /** @param {boolean} sealed */
  function appKeyForm(sealed) {
    var made = form({
      title: sealed ? "Replace the GitHub App's key" : "Add a GitHub App's key",
      about: [
        "The App's page on GitHub has its ID, and makes private keys (Generate a private key). The box checks the key with GitHub before it seals it, then works on GitHub as the App.",
      ],
      fields: [
        field("App ID", { name: "app_id", inputmode: "numeric", pattern: "[0-9]{1,12}", required: true }),
        field("Private key (.pem)", { name: "key", type: "file", accept: ".pem,application/x-pem-file" }),
      ],
      confirm: sealed ? "Replace the key" : "Seal the key",
      pending: "Probing and sealing…",
      send: function (data, files) {
        var chosen = files.key || null;
        var problem = view.keyProblem(chosen);
        if (problem !== null || chosen === null) {
          made.refuse(problem || "");
          return Promise.resolve(false);
        }
        return chosen
          .text()
          .then(function (key) {
            return ask("github.set_app", { app_id: String(data.get("app_id") || "").trim(), key: key });
          })
          .then(function () {
            delete tested.app;
            say("The App's key is sealed: the box works on GitHub as the App.");
            read();
            return true;
          });
      },
    });
    return made.el;
  }

  /** @param {boolean} replacing */
  function createAppForm(replacing) {
    /** @type {ReturnType<typeof form>} */
    var made;
    var workflows = h("label", {}, [h("input", { type: "checkbox", name: "workflows", id: "f-workflows" }), " Let it push changes to ", h("code", { text: ".github/workflows" })]);
    var org = h("label", {}, [h("input", { type: "checkbox", name: "org", id: "f-org" }), " This is an organisation"]);
    var owner = field("Owner of the repositories", { name: "owner", maxlength: "39" });
    var ownerInput = /** @type {HTMLInputElement} */ (owner.querySelector("input"));
    // prefilled with the configured repositories' owner when they share one
    repos().then(function (configured) {
      if (ownerInput.value === "") ownerInput.value = view.ownerOf(configured);
    }, function () {});
    made = form({
      title: "Create the box's GitHub App",
      about: [
        "GitHub makes a private App with the permissions abox needs and no webhook. A private App installs only on its owner, so it belongs to the owner of the box's repositories.",
        "Sign in to GitHub as that owner (for an organisation, a member who may create its Apps), then click Create GitHub App. GitHub sends you back here, and the App's key goes straight to the box, sealed.",
      ].concat(replacing ? ["The App key sealed now is replaced by the new App's."] : []),
      fields: [
        field("Name (optional)", { name: "name", maxlength: "34", placeholder: "abox-<this box>" }),
        owner,
        org,
        workflows,
      ],
      confirm: "Continue to GitHub",
      pending: "Preparing…",
      send: function (data) {
        var fields = { name: String(data.get("name") || ""), owner: String(data.get("owner") || ""), org: data.get("org") === "on", workflows: data.get("workflows") === "on" };
        var begin = view.beginArgs(fields);
        if (begin.problem !== null) {
          made.refuse(begin.problem);
          return Promise.resolve(false);
        }
        // the UI's page broker sends the whole window to the box's form page, which posts to GitHub; the form stays pending
        return abox.handoff("github.app_begin", begin.args).then(function () {
          return false;
        });
      },
    });
    return made.el;
  }

  /** @param {"app" | "token"} to */
  function switchForm(to) {
    var words = view.switchWords(to);
    return form({
      title: words.title,
      about: [words.body],
      fields: [],
      confirm: words.confirm,
      pending: "Switching…",
      send: function () {
        return ask("github.use", { mode: to }).then(function () {
          say(to === "app" ? "The box works on GitHub as the App." : "The box works on GitHub with the token.");
          read();
          return true;
        });
      },
    }).el;
  }

  // ---- back from GitHub: the hand-off's callback converted the App (`?op=`)

  /** @type {ReturnType<typeof setTimeout> | null} */
  var installTimer = null;

  function stopInstall() {
    if (installTimer !== null) clearTimeout(installTimer);
    installTimer = null;
  }

  function closeReturned() {
    stopInstall();
    returnedEl.hidden = true;
    returnedEl.replaceChildren();
  }

  /**
   * The section's header: its state's icon, a title and a sentence, the actions (Close last).
   * @param {"info" | "ok" | "error"} tone
   * @param {(Node | string)[]} title
   * @param {string} sentence
   * @param {HTMLElement[]} actions
   * @param {HTMLElement[]} [body]
   */
  function returnedShows(tone, title, sentence, actions, body) {
    var close = h("button", { type: "button", class: "xs", text: "Close" });
    close.addEventListener("click", closeReturned);
    returnedEl.replaceChildren.apply(
      returnedEl,
      [
        h("div", { class: "section-header" }, [
          h("div", {}, [icon(tone), h("div", {}, [h("h2", {}, title), h("p", { text: sentence })])]),
          h("div", { class: "actions" }, actions.concat(tone === "info" ? [] : [close])),
        ]),
      ].concat(body || []),
    );
    returnedEl.hidden = false;
  }

  /** @param {string} id */
  function followReturned(id) {
    returnedShows("info", ["GitHub has made the App"], "The box is sealing its key and checking it with GitHub…", []);
    answered(abox.poll(id)).then(
      function (answer) {
        var app = /** @type {AppConverted} */ (answer);
        read();
        var installing = h("div", { "data-installation": "" });
        var install = h("button", { type: "button", class: "xs primary", text: "Install it on GitHub" });
        install.addEventListener("click", function () {
          // the UI names GitHub's host and opens the tab on the admin's click; a page opens nothing itself
          abox.openLink(app.install_url).catch(function (/** @type {unknown} */ error) {
            say(messageOf(error));
          });
        });
        returnedShows(
          "ok",
          ["The App ", h("code", { text: app.slug }), " is created"],
          "Its key is sealed on the box, which works on GitHub as it now. Install it on the box's repositories: it reaches only those it is installed on.",
          [install],
          [installing],
        );
        repos().then(
          function (configured) {
            if (configured.length === 0) installing.replaceChildren(h("p", { class: "empty", text: "The box has no repository yet: add one, then install the App on it." }));
            else watchInstall(installing, configured, Date.now());
          },
          function (error) {
            installing.replaceChildren(h("p", { class: "alert error", text: messageOf(error) }));
          },
        );
      },
      function (error) {
        returnedShows("error", ["The App was not added"], messageOf(error), []);
      },
    );
  }

  /** @param {HTMLElement} where @param {string[]} configured @param {number} started */
  function watchInstall(where, configured, started) {
    stopInstall();
    ask("github.app_status").then(
      function (answer) {
        var state = view.installation(/** @type {AppStatus} */ (answer), configured);
        var list = h(
          "ul",
          { class: "list", "aria-label": "The App's installation" },
          state.repos.map(function (repo) {
            return h("li", { class: "row" }, [
              h("span", { class: "lead" }, [icon("repository")]),
              h("div", { class: "main" }, [h("div", { class: "title", text: repo.slug })]),
              statusEl({ text: repo.words, tone: repo.tone }),
            ]);
          }),
        );
        /** @type {HTMLElement} */
        var next;
        if (state.next === "done") next = h("p", { class: "section-footer", text: "The App reaches every repository of the box." });
        else {
          var check = h("button", { type: "button", class: "xs", text: "Check now" });
          check.addEventListener("click", function () {
            watchInstall(where, configured, started);
          });
          next = h("div", { class: "section-footer actions" }, [h("span", { text: "Looked at every 15 seconds." }), check]);
          if (Date.now() - started < view.INSTALL_WINDOW_MS) {
            installTimer = setTimeout(function () {
              watchInstall(where, configured, started);
            }, view.INSTALL_POLL_MS);
          }
        }
        where.replaceChildren(list, next);
      },
      function (error) {
        where.replaceChildren(h("p", { class: "alert error", text: messageOf(error) }));
      },
    );
  }

  modeEl.textContent = "Reading the box's credentials…";
  if (abox.returned !== null) followReturned(abox.returned);
  read();
})();
