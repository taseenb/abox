// site.js: the page's one script, plain and small: the theme's toggle, the header's hairline once the page scrolls, the
// harness's switches, the small-screen menu's closing and the code blocks' copy buttons. Without it the page is whole:
// the system's theme, no toggle and no switch (each harness's commands show), a menu that opens and closes by itself (a
// <details>), and no copy button. Its words are the page's (data-label-*), none here.
(() => {
  const root = document.documentElement;
  const KEY = "starlight-theme";
  const ORDER = ["system", "light", "dark"];
  const current = () => (root.dataset.theme === "light" || root.dataset.theme === "dark" ? root.dataset.theme : "system");

  const toggle = document.querySelector("[data-theme-toggle]");
  if (toggle) {
    const label = () => {
      toggle.textContent = toggle.getAttribute(`data-label-${current()}`);
    };
    toggle.addEventListener("click", () => {
      const next = ORDER[(ORDER.indexOf(current()) + 1) % ORDER.length];
      try {
        if (next === "system") localStorage.removeItem(KEY);
        else localStorage.setItem(KEY, next);
      } catch {
        // storage refused: the choice lasts this visit
      }
      if (next === "system") delete root.dataset.theme;
      else root.dataset.theme = next;
      label();
    });
    label();
    toggle.hidden = false;
  }

  // the harness that the reader chose: one value for the page, data-harness on <html>, that every switch sets and shows
  const picks = document.querySelectorAll(".abox-pick input");
  const pick = (harness) => {
    root.dataset.harness = harness;
    for (const input of picks) input.checked = input.value === harness;
  };
  for (const input of picks) {
    input.addEventListener("change", () => {
      const before = input.getBoundingClientRect().top;
      pick(input.value);
      // the words above may take another line: the switch stays under the pointer
      window.scrollBy(0, input.getBoundingClientRect().top - before);
      try {
        localStorage.setItem("abox-harness", input.value);
      } catch {
        // storage refused: the choice lasts this visit
      }
    });
  }
  if (root.dataset.harness) pick(root.dataset.harness);

  const header = document.querySelector("[data-header]");
  if (header) {
    const mark = () => header.toggleAttribute("data-scrolled", window.scrollY > 0);
    window.addEventListener("scroll", mark, { passive: true });
    mark();
  }

  // a code block's copy button: shown only where the clipboard can be written; it copies the block's lines, without the comments, and says so
  // for 2 seconds
  if (navigator.clipboard && window.isSecureContext) {
    for (const button of document.querySelectorAll("[data-copy]")) {
      const codes = [...(button.parentElement?.querySelectorAll("pre") ?? [])];
      if (!codes.length) continue;
      let timer;
      button.addEventListener("click", () => {
        // the chosen harness's, where the block has one for each
        const code = codes.find((one) => one.getClientRects().length) ?? codes[0];
        navigator.clipboard.writeText((code.textContent ?? "").split("\n").filter((line) => line && !line.startsWith("#")).join("\n")).then(() => {
          button.textContent = button.getAttribute("data-label-copied");
          clearTimeout(timer);
          timer = setTimeout(() => {
            button.textContent = button.getAttribute("data-label-copy");
          }, 2000);
        }, () => {});
      });
      button.hidden = false;
    }
  }

  for (const menu of document.querySelectorAll("details[data-menu]")) {
    menu.addEventListener("click", (event) => {
      if (event.target.closest("a")) menu.open = false;
    });
    document.addEventListener("click", (event) => {
      if (menu.open && !menu.contains(event.target)) menu.open = false;
    });
    document.addEventListener("keydown", (event) => {
      if (event.key === "Escape" && menu.open) {
        menu.open = false;
        menu.querySelector("summary")?.focus();
      }
    });
  }
})();
