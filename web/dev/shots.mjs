// node dev/shots.mjs ORIGIN GRANT OUTDIR: screenshots of the web UI's pages in headless Chrome over its debugging
// protocol, at 1440 and 390 px, light and dark (the system theme, emulated). dev/shots.sh runs it on the preview
// fixture. PAGES (comma-separated paths), WIDTHS and THEMES limit it. With `/` among the pages it also takes the ask
// panel over the page: empty, waiting, answered and failed (the fixture streams an answer a line at a time over about 3
// s, and the question "error" fails after a piece), into OUTDIR/ask/. With `/ask` it takes the Ask page in the same
// states and stopped, into OUTDIR/ask-page/, the window only, because the question box is at the window's foot. Both
// also take the answer's proposed changes and their Reviews. ASK=0 leaves both out.
import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [ORIGIN, GRANT, OUT] = process.argv.slice(2);
if (!ORIGIN || !GRANT || !OUT) throw new Error("usage: node dev/shots.mjs ORIGIN GRANT OUTDIR");
const CHROME = process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const ALL = [
  "/",
  "/swarm",
  "/runs",
  "/stats",
  "/search?q=test",
  "/logs",
  "/ask",
  "/health",
  "/health/harnesses",
  "/health/doctor",
  "/health/audit",
  "/config/repos",
  "/config/extensions",
  "/config/limits",
  "/config/prompts",
  "/config/skills",
  "/config/editor",
  "/settings/providers",
  "/settings/credentials",
  "/settings/models",
  // every first-party extension page the fixture places (runner/dev/fixture.ts); /look is a dev server page only
  "/settings/x/claude-code",
  "/settings/x/github",
  "/settings/x/hindsight",
  "/settings/x/opencode",
];
const PAGES = process.env.PAGES ? process.env.PAGES.split(",") : ALL;
const WIDTHS = (process.env.WIDTHS ?? "1440,390").split(",").map(Number);
const THEMES = (process.env.THEMES ?? "light,dark").split(",");
const PORT = Number(process.env.CDP_PORT ?? 9345);

const slug = (path) => (path === "/" ? "overview" : path.replace(/^\//, "").replace(/[/?=&]/g, "-"));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
mkdirSync(OUT, { recursive: true });
const profile = mkdtempSync(join(tmpdir(), "abox-shots-"));
const chrome = spawn(CHROME, ["--headless=new", "--disable-gpu", "--hide-scrollbars", `--remote-debugging-port=${PORT}`, `--user-data-dir=${profile}`, "--no-first-run", "about:blank"], { stdio: "ignore" });
let failures = 0;
try {
  let target;
  for (let i = 0; i < 50 && !target; i++) {
    await sleep(200);
    try {
      target = (await (await fetch(`http://127.0.0.1:${PORT}/json`)).json()).find((t) => t.type === "page");
    } catch {
      // not up yet
    }
  }
  if (!target) throw new Error("Chrome's debugging port did not answer");
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((r) => ws.addEventListener("open", r, { once: true }));
  let n = 0;
  const pending = new Map();
  ws.addEventListener("message", (e) => {
    const m = JSON.parse(e.data);
    if (m.id && pending.has(m.id)) {
      pending.get(m.id)(m.result ?? m.error);
      pending.delete(m.id);
    }
  });
  const send = (method, params = {}) =>
    new Promise((r) => {
      const id = ++n;
      pending.set(id, r);
      ws.send(JSON.stringify({ id, method, params }));
    });
  const evaluate = async (expression) => (await send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true })).result?.value;
  // the ask panel over the page: its four states, the viewport only (the sheet is fixed to it); the failures' count
  const askShots = async (suffix) => {
    const dir = join(OUT, "ask");
    mkdirSync(dir, { recursive: true });
    const until = async (expression, ms) => {
      for (const end = Date.now() + ms; Date.now() < end; await sleep(100)) if (await evaluate(expression)) return true;
      return false;
    };
    const shoot = async (state) => {
      const file = join(dir, `${state}-${suffix}.png`);
      writeFileSync(file, Buffer.from((await send("Page.captureScreenshot", { format: "png" })).data, "base64"));
      console.log("shot", file);
    };
    const ask = async (question) => {
      await evaluate(`document.querySelector('[role="dialog"] textarea').focus()`);
      await send("Input.insertText", { text: question });
      await evaluate(`[...document.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent.trim() === "Ask").click()`);
    };
    const inPanel = (text) => `(document.querySelector('[role="dialog"]')?.innerText ?? "").includes(${JSON.stringify(text)})`;
    await evaluate(`document.querySelector('button[aria-label="Ask abox"]').click()`);
    if (!(await until(`!!document.querySelector('[role="dialog"] textarea')`, 8000))) {
      console.log("FAIL", "the ask panel did not open");
      return 1;
    }
    await sleep(400);
    await shoot("empty");
    await ask("How do I add a repository?");
    if (!(await until(inPanel("Asking abox"), 3000))) console.log("FAIL", "the ask panel shows no waiting line");
    await sleep(1000);
    await shoot("waiting");
    const answered = await until(inPanel("unpriced"), 12000);
    await sleep(300);
    await shoot("answered");
    // the changes the answer proposes, under it
    const proposed = await evaluate(
      `(() => { const s = document.querySelector('[role="dialog"] section[aria-label="Proposed changes"]'); s?.scrollIntoView({ block: "center" }); return !!s; })()`,
    );
    await sleep(300);
    await shoot("proposals");
    await ask("error");
    const failed = await until(`!!document.querySelector('[role="dialog"] [role="alert"]')`, 8000);
    await sleep(300);
    await shoot("error");
    await evaluate(`window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }))`);
    if (!answered || !proposed || !failed) console.log("FAIL", "the ask panel did not show", !answered ? "the answer" : !proposed ? "the proposals" : "the failure");
    return answered && proposed && failed ? 0 : 1;
  };
  // the Ask page: its four states, the window only; Enter asks, as a person types it
  const askPageShots = async (suffix) => {
    const dir = join(OUT, "ask-page");
    mkdirSync(dir, { recursive: true });
    const until = async (expression, ms) => {
      for (const end = Date.now() + ms; Date.now() < end; await sleep(100)) if (await evaluate(expression)) return true;
      return false;
    };
    const shoot = async (state) => {
      const file = join(dir, `${state}-${suffix}.png`);
      writeFileSync(file, Buffer.from((await send("Page.captureScreenshot", { format: "png" })).data, "base64"));
      console.log("shot", file);
    };
    const ask = async (question) => {
      await evaluate(`document.querySelector('main textarea').focus()`);
      await send("Input.insertText", { text: question });
      for (const type of ["rawKeyDown", "keyUp"]) await send("Input.dispatchKeyEvent", { type, key: "Enter", code: "Enter", windowsVirtualKeyCode: 13 });
    };
    const inMain = (text) => `(document.querySelector("main")?.innerText ?? "").includes(${JSON.stringify(text)})`;
    if (!(await until(`!!document.querySelector("main textarea")`, 8000))) {
      console.log("FAIL", "the Ask page has no question box");
      return 1;
    }
    await sleep(300);
    await shoot("empty");
    await ask("How do I add a repository?");
    if (!(await until(inMain("Asking abox"), 3000))) console.log("FAIL", "the Ask page shows no waiting line");
    await sleep(1000);
    await shoot("waiting");
    const answered = await until(inMain("unpriced"), 12000);
    await sleep(300);
    await shoot("answered");
    // the changes the answer proposes, then the skill's Review: its plan, each file's whole text; Escape cancels it
    const proposed = await evaluate(
      `(() => { const s = document.querySelector('main section[aria-label="Proposed changes"]'); s?.scrollIntoView({ block: "center" }); return !!s; })()`,
    );
    await sleep(300);
    await shoot("proposals");
    await evaluate(`[...document.querySelectorAll('main section[aria-label="Proposed changes"] button')].find((b) => (b.getAttribute("aria-label") ?? "").startsWith("Review: Save the skill"))?.click()`);
    const reviewed = await until(`(document.querySelector('[role="dialog"]')?.innerText ?? "").includes("Its files:")`, 8000);
    await sleep(300);
    await shoot("review-skill");
    const escape = async () => {
      await evaluate(`window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }))`);
      await until(`!document.querySelector('[role="dialog"]')`, 3000);
    };
    await escape();
    const review = (summary) =>
      evaluate(`[...document.querySelectorAll('main section[aria-label="Proposed changes"] button')].find((b) => b.getAttribute("aria-label") === ${JSON.stringify(`Review: ${summary}`)})?.click()`);
    const inDialog = (text) => `(document.querySelector('[role="dialog"]')?.innerText ?? "").includes(${JSON.stringify(text)})`;
    // the harness the box has already: its plan changes nothing, so the Review says so and offers no Apply
    await review("Make opencode the harness of runs that name none");
    const unchanged = await until(inDialog("Nothing to change"), 8000);
    await sleep(300);
    await shoot("review-unchanged");
    await escape();
    // an extension with options: the Review asks for them first, then plans with them
    await review("Add the extension hindsight");
    const optioned = await until(inDialog("llm.provider"), 8000);
    await sleep(300);
    await shoot("review-options");
    await evaluate(`(() => {
      const dialog = document.querySelector('[role="dialog"]');
      const set = (name, value) => {
        const input = [...dialog.querySelectorAll("label")].find((l) => l.textContent.trim().startsWith(name))?.control;
        if (!input) return;
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, value);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      };
      set("llm.provider", "deepseek");
      set("llm.model", "deepseek-flash");
      [...dialog.querySelectorAll("button")].find((b) => b.textContent.trim() === "Plan")?.click();
    })()`);
    const extPlanned = await until(inDialog("extensions.hindsight"), 8000);
    await sleep(300);
    await shoot("review-ext-plan");
    await escape();
    await ask("error");
    const failed = await until(`!!document.querySelector('main [role="alert"]')`, 8000);
    await sleep(300);
    await shoot("error");
    // stopped partway: the text so far stays, marked incomplete
    await ask("How do I add a repository?");
    await until(inMain("Asking abox"), 3000);
    await sleep(1200);
    await evaluate(`[...document.querySelectorAll("main button")].find((b) => b.textContent.trim() === "Stop")?.click()`);
    const stopped = await until(inMain("Stopped. The answer is incomplete."), 3000);
    await sleep(300);
    await shoot("stopped");
    const shown = {
      "the answer": answered,
      "the proposals": proposed,
      "the skill's Review": reviewed,
      "a Review that changes nothing": unchanged,
      "an extension's options": optioned,
      "the extension's plan": extPlanned,
      "the failure": failed,
      "a stopped answer": stopped,
    };
    const missing = Object.entries(shown).find(([, ok]) => !ok)?.[0];
    if (missing !== undefined) console.log("FAIL", "the Ask page did not show", missing);
    return missing === undefined ? 0 : 1;
  };
  await send("Page.enable");
  await send("Page.navigate", { url: `${ORIGIN}/#grant=${GRANT}` });
  await sleep(3000);
  for (const theme of THEMES) {
    await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: theme }] });
    for (const width of WIDTHS) {
      await send("Emulation.setDeviceMetricsOverride", { width, height: width < 600 ? 844 : 1000, deviceScaleFactor: 1, mobile: width < 600 });
      for (const path of PAGES) {
        await send("Page.navigate", { url: `${ORIGIN}${path}` });
        // the page has drawn when its main holds a heading and no "Loading…" is left (12 s at most)
        const end = Date.now() + 12_000;
        while (Date.now() < end) {
          const ready = await evaluate(`(() => { const m = document.querySelector("main"); return !!m && !!m.querySelector("h1") && !/Loading…/.test(m.innerText); })()`);
          if (ready) break;
          await sleep(300);
        }
        await sleep(600);
        const broken = await evaluate(`/Something went wrong/.test(document.body.innerText)`);
        if (broken) {
          failures++;
          console.log("FAIL", path, "shows an error");
        }
        const file = join(OUT, `${slug(path)}-${width}-${theme}.png`);
        writeFileSync(file, Buffer.from((await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true })).data, "base64"));
        console.log("shot", file);
        if (path === "/" && process.env.ASK !== "0") failures += await askShots(`${width}-${theme}`);
        if (path === "/ask" && process.env.ASK !== "0") failures += await askPageShots(`${width}-${theme}`);
      }
    }
  }
  ws.close();
} catch (e) {
  failures++;
  console.log("FAIL", e?.message ?? e);
} finally {
  const exited = new Promise((r) => chrome.once("exit", r));
  chrome.kill();
  await Promise.race([exited, sleep(5000)]);
  rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
console.log(failures === 0 ? "SHOTS OK" : `SHOTS: ${failures} failure(s)`);
process.exit(failures === 0 ? 0 : 1);
