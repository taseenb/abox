// abox ext preview's host page: it frames the extension's page as abox's Settings does (the same sandbox and referrer
// policy, the theme sent on load) and is the page's broker (web/src/lib/page-broker.ts is the box's). Each call goes
// to the preview server on this machine (POST /call, with the token of the link it printed), which runs the
// extension's own op here or answers one of the box's reads from --answers. The page's frame cannot fetch: only this
// page does.
"use strict";
(function () {
  var grant = /^#grant=([0-9a-f]+)/.exec(location.hash);
  var frame = document.getElementById("page");
  var toggle = document.getElementById("theme");
  var theme = "light";

  function sendTheme() {
    if (frame.contentWindow) frame.contentWindow.postMessage({ abox: "theme", theme: theme }, "*");
  }
  frame.addEventListener("load", sendTheme);
  toggle.addEventListener("click", function () {
    theme = theme === "dark" ? "light" : "dark";
    document.documentElement.classList.toggle("dark", theme === "dark");
    document.documentElement.classList.toggle("light", theme === "light");
    toggle.textContent = theme === "dark" ? "Light" : "Dark";
    sendTheme();
  });

  window.addEventListener("message", function (event) {
    var target = frame.contentWindow;
    var data = event.data;
    if (event.source !== target || event.origin !== "null") return;
    if (data === null || typeof data !== "object" || data.abox !== "call" || typeof data.id !== "number") return;
    function reply(body) {
      if (frame.contentWindow !== target) return;
      body.abox = "reply";
      body.id = data.id;
      target.postMessage(body, "*");
    }
    if (grant === null) {
      reply({ ok: false, error: { kind: "unauthorized", message: "open the whole link abox ext preview printed, with its #grant= part" } });
      return;
    }
    fetch("/call", { method: "POST", headers: { "Content-Type": "application/json", "X-Abox-Preview": grant[1] }, body: JSON.stringify(data) })
      .then(function (res) {
        return res.json();
      })
      .then(reply, function (e) {
        reply({ ok: false, error: { kind: "unreachable", message: "the preview server does not answer: " + e.message } });
      });
  });
})();
