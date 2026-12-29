// Development only: the fixture page's script. It asks the box through the kit (`abox`), never by itself.
"use strict";
(function () {
  var said = document.getElementById("said");
  var say = function (text) {
    said.textContent = text;
  };
  var showTheme = function (theme) {
    document.getElementById("theme").textContent = theme;
  };
  showTheme(abox.theme());
  abox.onTheme(showTheme);

  function read() {
    abox.op("auth.status").then(function (view) {
      var rows = document.getElementById("rows");
      rows.textContent = "";
      view.credentials.forEach(function (credential) {
        var li = document.createElement("li");
        var name = document.createElement("span");
        name.textContent = credential.label;
        var badge = document.createElement("span");
        badge.className = credential.sealed ? "badge ok" : "badge warn";
        badge.textContent = credential.sealed ? "sealed" : "missing";
        li.append(name, badge);
        rows.append(li);
      });
      say("Read " + view.credentials.length + " credentials.");
    }, function (error) {
      say(error.kind + ": " + error.message);
    });
  }

  document.getElementById("read").addEventListener("click", read);
  document.getElementById("test").addEventListener("click", function () {
    abox.op("auth.test", { which: "gh" }).then(function () {
      say("The token's test passed.");
    }, function (error) {
      say(error.kind + ": " + error.message);
    });
  });
  document.getElementById("undeclared").addEventListener("click", function () {
    abox.op("config.read").then(function () {
      say("config.read answered: the broker should have refused it");
    }, function (error) {
      say(error.kind + ": " + error.message);
    });
  });
  read();
})();
