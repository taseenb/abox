// theme.js: loaded in the <head> with no defer, so it runs before the first paint. The reader's two choices, kept in
// localStorage: "starlight-theme", light or dark (the docs' key, so both parts of the site have one theme; with none the page follows
// the system), and
// "abox-harness", the harness that the page shows (OpenCode until one is chosen, src/parts/harness.tsx). A file, not
// an inline script, so the page's Content-Security-Policy needs no 'unsafe-inline'.
document.documentElement.dataset.harness = "opencode";
try {
  const theme = localStorage.getItem("starlight-theme");
  if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
  if (localStorage.getItem("abox-harness") === "claude-code") document.documentElement.dataset.harness = "claude-code";
} catch {
  // storage refused: the system's theme, and OpenCode
}
