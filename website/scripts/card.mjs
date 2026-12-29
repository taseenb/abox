// card.mjs: takes the picture of the social card, card/social-card.png, with Chrome (`npm run card`), and writes next to it
// the SHA-256 of the SVG it is of. By hand, when the card's drawing or its line changes: tests/website.test.sh says so.
// CHROME names another Chrome.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

import { copy } from "../src/copy.ts";
import { cardOf } from "./assets.mjs";

const WEBSITE = fileURLToPath(new URL("..", import.meta.url));
const FONTS = join(WEBSITE, "..", "brand", "fonts");
const { look } = JSON.parse(readFileSync(join(WEBSITE, "..", "brand", "tokens.json"), "utf8"));
const svg = cardOf(copy.card, look);
const faces = JSON.parse(readFileSync(join(FONTS, "fonts.json"), "utf8")).families.map((f) =>
  `@font-face{font-family:"${f.family}";font-weight:${f.weight};src:url(data:font/woff2;base64,${readFileSync(join(FONTS, f.file)).toString("base64")})}`);
const sans = JSON.parse(readFileSync(join(FONTS, "fonts.json"), "utf8")).families.find((f) => f.roles.includes("ui")).family;

const dir = mkdtempSync(join(tmpdir(), "abox-card-"));
try {
  writeFileSync(join(dir, "card.html"), `<!doctype html><style>${faces.join("")}html,body{margin:0;background:#070707}svg{display:block;font-family:"${sans}",sans-serif}</style>${svg}`);
  const chrome = process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
  execFileSync(chrome, ["--headless", "--disable-gpu", "--hide-scrollbars", "--force-device-scale-factor=1", "--window-size=1200,630",
    "--virtual-time-budget=2000", `--user-data-dir=${join(dir, "profile")}`, `--screenshot=${join(dir, "card.png")}`, `file://${join(dir, "card.html")}`], { timeout: 60_000, stdio: "ignore" });
  mkdirSync(join(WEBSITE, "card"), { recursive: true });
  writeFileSync(join(WEBSITE, "card", "social-card.png"), readFileSync(join(dir, "card.png")));
  writeFileSync(join(WEBSITE, "card", "social-card.svg.sha256"), `${createHash("sha256").update(svg).digest("hex")}\n`);
} finally {
  rmSync(dir, { recursive: true, force: true, maxRetries: 5 });
}
console.log("card: website/card/social-card.png");
