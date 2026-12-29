// @ts-check
// The GitHub page's Repositories table: the rows `abox github` prints (repos.host, the provider's own words), each
// with the link its problem names, and a line when the box is not connected yet. A classic script, after view.js: it
// sets the global `githubRepos` (app.js reads it again after each change of a credential, and builds its rows with its
// `h` and `statusEl`).

var githubRepos = (function () {
  "use strict";
  var view = githubView;

  /**
   * An element with its attributes (`text`: its text; false: left out).
   * @param {string} tag
   * @param {Record<string, string | boolean>} [props]
   * @param {(Node | string | null)[]} [children]
   * @returns {HTMLElement}
   */
  function h(tag, props, children) {
    var el = document.createElement(tag);
    var all = props || {};
    for (var key in all) {
      var value = all[key];
      if (value === false) continue;
      if (key === "text") el.textContent = String(value);
      else el.setAttribute(key, value === true ? "" : value);
    }
    (children || []).forEach(function (child) {
      if (child !== null) el.append(child);
    });
    return el;
  }

  var icon = abox.ui.icon;

  /** @param {{ text: string, tone: string }} badge */
  function statusEl(badge) {
    return abox.ui.status(badge.text, /** @type {"" | "ok" | "warn" | "error"} */ (badge.tone));
  }

  /** @param {RepoRow} repo */
  function rowEl(repo) {
    /** @type {HTMLElement[]} */
    var actions = [];
    if (repo.link !== null) {
      var link = repo.link;
      var button = h("button", { type: "button", class: "xs", text: "Open on GitHub" });
      // the UI names GitHub's host and opens the tab on the admin's click; a page opens nothing itself
      button.addEventListener("click", function () {
        abox.openLink(link).catch(function () {
          return undefined;
        });
      });
      actions.push(button);
    }
    return h("li", { class: "row", "aria-label": repo.slug }, [
      h("span", { class: "lead" }, [icon("repository")]),
      h("div", { class: "main" }, [h("div", { class: "title", text: repo.slug }), h("div", { class: "meta", text: repo.text })]),
      statusEl(repo.status),
      h("div", { class: "actions" }, actions),
    ]);
  }

  function read() {
    var found = document.getElementById("repos");
    var line = document.getElementById("repos-line");
    if (found === null || line === null) return Promise.resolve();
    var list = /** @type {HTMLElement} */ (found);
    var shown = /** @type {HTMLElement} */ (line);
    return abox.op("repos.host").then(
      function (answer) {
        var host = /** @type {HostView} */ (answer);
        list.replaceChildren.apply(list, view.repoRows(host).map(rowEl));
        var said = view.hostLine(host);
        shown.className = said === null ? "section-footer" : said.tone === "error" ? "alert error" : "section-footer";
        shown.textContent = said === null ? "" : said.text;
      },
      function (/** @type {unknown} */ error) {
        list.replaceChildren();
        shown.className = "alert error";
        shown.textContent = "Could not read the box's repositories. " + view.sentence(error instanceof Error ? error.message : "the request failed");
      },
    );
  }

  return Object.freeze({ read: read, h: h, statusEl: statusEl });
})();
