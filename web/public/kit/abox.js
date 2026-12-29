// abox's page kit, the script: the page's half of the broker's protocol (web/src/lib/page-broker.ts is the UI's). A
// page is sandboxed in an opaque origin, with no cookie and no fetch: it asks the box through the UI that frames it,
// and only for the operations its manifest declares (`web.ops`). Load it as a classic script, before the page's own:
//   <script src="/kit/abox.js"></script>
// (a module script from an opaque origin is a CORS request, which the box does not answer). Types: web/kit/abox.d.ts.
// `abox.ui` builds the markup of the kit's styles (/kit/abox.css, icons.css). Tests run this file on a stub broker
// (web/kit/stub.js), so the helpers have one copy.
"use strict";
(function () {
  var OP_ID = /^[0-9a-f]{16}$/;
  var framed = window.parent !== window;
  var pending = new Map();
  var next = 1;
  var listeners = [];
  var theme = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";

  function applyTheme(value) {
    theme = value === "dark" ? "dark" : "light";
    var root = document.documentElement;
    root.classList.toggle("dark", theme === "dark");
    root.classList.toggle("light", theme === "light");
    for (var i = 0; i < listeners.length; i += 1) listeners[i](theme);
  }

  function failure(error) {
    var e = new Error(error && typeof error.message === "string" ? error.message : "the request failed");
    e.name = "AboxError";
    e.kind = error && typeof error.kind === "string" ? error.kind : "http";
    if (error && typeof error.status === "number") e.status = error.status;
    return e;
  }

  function call(kind, fields) {
    if (!framed) return Promise.reject(failure({ kind: "unframed", message: "this page asks the box from abox's Settings only" }));
    return new Promise(function (resolve, reject) {
      var id = next;
      next += 1;
      pending.set(id, { resolve: resolve, reject: reject });
      var message = { abox: "call", id: id, call: kind };
      for (var key in fields) if (Object.prototype.hasOwnProperty.call(fields, key)) message[key] = fields[key];
      window.parent.postMessage(message, location.origin);
    });
  }

  window.addEventListener("message", function (event) {
    if (!framed || event.source !== window.parent || event.origin !== location.origin) return;
    var data = event.data;
    if (data === null || typeof data !== "object") return;
    if (data.abox === "theme") return applyTheme(data.theme);
    if (data.abox !== "reply" || !pending.has(data.id)) return;
    var waiting = pending.get(data.id);
    pending.delete(data.id);
    if (data.ok === true) waiting.resolve(data.result);
    else waiting.reject(failure(data.error));
  });

  var op = new URLSearchParams(location.search).get("op");

  // abox.ui: the helpers the pages repeat, on the kit's classes.
  function el(tag, props) {
    var node = Object.assign(document.createElement(tag), props || {});
    for (var i = 2; i < arguments.length; i += 1) {
      if (arguments[i] !== null && arguments[i] !== undefined) node.append(arguments[i]);
    }
    return node;
  }
  function icon(kind) {
    var node = el("span", { className: "icon" });
    node.dataset.icon = kind;
    return node;
  }
  function status(text, tone) {
    return el("span", { className: ("status " + (tone || "")).trim() }, icon(tone || "neutral"), text);
  }
  function row(label) {
    var main = el("div", { className: "main" }, typeof label === "string" ? el("div", { className: "title", textContent: label }) : label);
    var node = el("li", { className: "row" }, main);
    for (var i = 1; i < arguments.length; i += 1) {
      var cell = arguments[i];
      if (cell !== null && cell !== undefined) node.append(typeof cell === "string" ? el("span", { className: "value", textContent: cell }) : cell);
    }
    return node;
  }
  function section(id, kind, title, line, actions) {
    var node = el("section", { className: "section" },
      el("div", { className: "section-header" },
        el("div", {}, icon(kind), el("div", {}, el("h2", { id: id, textContent: title }), line.length > 0 ? el.apply(null, ["p", {}].concat(line)) : null)),
        actions.length > 0 ? el.apply(null, ["div", { className: "actions" }].concat(actions)) : null));
    for (var i = 5; i < arguments.length; i += 1) {
      if (arguments[i] !== null && arguments[i] !== undefined) node.append(arguments[i]);
    }
    node.setAttribute("aria-labelledby", id);
    return node;
  }
  function button(text, onclick, size) {
    return el("button", { type: "button", className: size === undefined ? "xs" : size, textContent: text, onclick: onclick });
  }
  function failed(text) {
    return el("p", { className: "alert error", textContent: text });
  }
  function copyText(text) {
    return call("copy", { text: String(text) });
  }
  // a command to run on the box, in a box with its Copy button: the copy is the text shown; one that fails selects it
  function command(text) {
    var code = el("code", { textContent: text });
    var label = el("span", { textContent: "Copy" });
    var copy = el("button", { type: "button", className: "xs", title: "Copy the command" }, icon("copy"), label);
    var timer = 0;
    var said = function (words) {
      label.textContent = words;
      clearTimeout(timer);
      timer = setTimeout(function () {
        label.textContent = "Copy";
      }, 2000);
    };
    var select = function () {
      var range = document.createRange();
      range.selectNodeContents(code);
      var selection = document.getSelection ? document.getSelection() : null;
      if (selection) {
        selection.removeAllRanges();
        selection.addRange(range);
      }
    };
    copy.onclick = function () {
      copyText(text).then(
        function (result) {
          if (result && result.copied === true) return said("Copied");
          select();
          said("Selected");
        },
        function () {
          select();
          said("Selected");
        },
      );
    };
    return el("div", { className: "command" }, code, copy);
  }

  window.abox = Object.freeze({
    /** Asks the admin helper for a declared operation; resolves to its result, rejects with an AboxError (kind, status). */
    op: function (name, args) {
      return call("op", { name: name, args: args || {} });
    },
    /** The operation this page came back with from a hand-off (`?op=`), or null. */
    returned: op !== null && OP_ID.test(op) ? op : null,
    /** Waits for the operation `returned` names; resolves to its result. */
    poll: function (id) {
      return call("poll", { op: id });
    },
    /** Begins a declared hand-off: the box sends the whole window to the other site, then back to this page with `?op=`. */
    handoff: function (name, args) {
      return call("handoff", { name: name, args: args || {} });
    },
    /**
     * Asks the UI to open an https link in a new tab: it names the link's host to the admin, and opens it on their
     * click; resolves to {opened}. A page opens nothing itself (its frame has no allow-popups).
     */
    openLink: function (url) {
      return call("openLink", { url: String(url) });
    },
    /**
     * Asks the UI to copy one line of text to the clipboard, on the admin's click (the frame cannot); resolves to
     * {copied}. The UI refuses more than one line, a control character, or more than 1000 characters.
     */
    copy: copyText,
    /** "light" or "dark", the UI's. */
    theme: function () {
      return theme;
    },
    /** Called with the theme whenever the UI's changes. */
    onTheme: function (listener) {
      listeners.push(listener);
    },
    /** The markup helpers (web/kit/abox.d.ts, AboxUI). */
    ui: Object.freeze({ el: el, icon: icon, status: status, row: row, section: section, button: button, failed: failed, command: command }),
  });

  applyTheme(theme);
})();
