// The site's hand-written pages against the code. Prints one problem per line, FILE:LINE: MESSAGE, for:
//   - an `abox VERB [SUBVERB]` that is no command (the subverb of a group, an alias word's verb, a top-level word);
//   - a config key path (`limits.x`, `extensions.ID.OPTION...`, or the keys of a config JSON block) the schema has not:
//     the Config struct's config tags (cli/internal/box/configtype.go, limits.go, configpeople.go, configbindings.go) and the first-party manifests' options;
//   - a top-level verb of `abox commands` that no hand-written page names (`abox VERB`), FILE "site".
// Usage: node tests/lib/site-drift.mjs REPO COMMANDS_ALL_JSON COMMANDS_JSON
// The pages: site/src/content/docs (its generated reference/ left out) and site/src/extensions.
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join, relative } from "node:path";

const [repo, allFile, visibleFile] = process.argv.slice(2);
const all = JSON.parse(readFileSync(allFile, "utf8")).commands.map((c) => c.command);
const visible = JSON.parse(readFileSync(visibleFile, "utf8")).commands.map((c) => c.command);

function walk(dir, skip, out = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (p === skip) continue;
    if (statSync(p).isDirectory()) walk(p, skip, out);
    else if (/\.mdx?$/.test(name)) out.push(p);
  }
  return out;
}
const docs = join(repo, "site/src/content/docs");
const pages = [...walk(docs, join(docs, "reference")), ...walk(join(repo, "site/src/extensions"), null)].sort();

// --- the command words ---------------------------------------------------------------------------------------------
const commands = new Set(all);
const top = new Set(all.map((c) => c.split(" ")[0]));
const groups = new Map(); // word -> its subverbs
for (const c of all) {
  const w = c.split(" ");
  if (w.length > 1) (groups.get(w[0]) ?? groups.set(w[0], new Set()).get(w[0])).add(w[1]);
}
// a harness's alias word (its manifest's provides["agent-harness@1"].alias) carries the harness verbs and `list`
const manifests = {};
for (const id of readdirSync(join(repo, "extensions"))) {
  try { manifests[id] = JSON.parse(readFileSync(join(repo, "extensions", id, "extension.json"), "utf8")); } catch { /* not one */ }
}
const aliasVerbs = new Set(["login", "logout", "status", "files", "list", "new", "edit", "remove"]);
const aliases = new Set();
// an extension's declared word (its manifest's commands): its verbs are the manifest's
const extWords = new Map();
for (const m of Object.values(manifests)) {
  const a = m.provides?.["agent-harness@1"]?.alias;
  if (a) aliases.add(a);
  if (m.commands?.word) extWords.set(m.commands.word, new Set(Object.keys(m.commands.verbs ?? {})));
}

// the command lines of a page: fenced lines and inline code spans, split at && ; | (as tests/docs.test.sh reads them)
function commandsOf(text) {
  const out = [];
  let fenced = false;
  text.split("\n").forEach((line, i) => {
    const segs = [];
    if (/^[ \t]*```/.test(line)) { fenced = !fenced; return; }
    if (fenced) segs.push(line);
    else for (const m of line.matchAll(/`([^`]+)`/g)) segs.push(m[1]);
    for (const seg of segs) for (let cmd of seg.split(/&&|;|\|/)) {
      cmd = cmd.replace(/#.*/, "").trim().replace(/^\$ /, "").replace(/^sudo( -u [A-Za-z_][\w-]*)?( -[A-Za-z]+)* /, "");
      while (/^[A-Z_]+=\S* /.test(cmd)) cmd = cmd.replace(/^[A-Z_]+=\S* /, "");
      if (/^abox( |$)/.test(cmd)) out.push({ line: i + 1, words: cmd.split(/\s+/).slice(1) });
    }
  });
  return out;
}
const word = /^[a-z][a-z-]*$/;
const problems = [];
const named = new Set();
const texts = {};
for (const p of pages) {
  const file = relative(repo, p);
  texts[file] = readFileSync(p, "utf8");
  for (const { line, words } of commandsOf(texts[file])) {
    let w = words;
    if (w[0] === "-b" || w[0] === "--box") w = w.slice(2);
    else if (/^--box=/.test(w[0] ?? "")) w = w.slice(1);
    const [a, b] = w;
    if (!a || !word.test(a) || a === "help") continue;
    const say = (m) => problems.push(`${file}:${line}: ${m}`);
    if (aliases.has(a)) {
      named.add(a);
      if (b && word.test(b) && !aliasVerbs.has(b)) say(`\`abox ${a} ${b}\`: the alias ${a} has no verb ${b}`);
      continue;
    }
    if (extWords.has(a)) {
      if (b && word.test(b) && !extWords.get(a).has(b)) say(`\`abox ${a} ${b}\`: the extension word ${a} has no verb ${b}`);
      continue;
    }
    if (!top.has(a)) { say(`\`abox ${a}\` is not a command`); continue; }
    named.add(a);
    if (groups.has(a) && b && word.test(b) && !commands.has(`${a} ${b}`))
      say(`\`abox ${a} ${b}\` is not a command (abox ${a} has: ${[...groups.get(a)].join(" ")})`);
  }
}
for (const v of new Set(visible.map((c) => c.split(" ")[0])))
  if (!named.has(v)) problems.push(`site:0: no hand-written page names \`abox ${v}\``);

// --- the config keys -----------------------------------------------------------------------------------------------
// The struct types of configtype.go, limits.go, configpeople.go and configbindings.go: name -> { tag: fieldType }
const go = ["configtype.go", "limits.go", "configpeople.go", "configbindings.go"].map((f) => readFileSync(join(repo, "cli/internal/box", f), "utf8")).join("\n");
const structs = {};
for (const m of go.matchAll(/^type (\w+) struct \{\n([\s\S]*?)^\}/gm)) {
  const fields = {};
  for (const f of m[2].matchAll(/^\s*\w+\s+(\S+)\s+`config:"([^"-][^"]*)"`/gm)) fields[f[2]] = f[1];
  structs[m[1]] = fields;
}
const goRoles = readFileSync(join(repo, "cli/internal/box/config.go"), "utf8").match(/^var Roles = \[\]string\{(.*)\}$/m);
if (!structs.Config || !structs.Limits || !goRoles) { console.log("site:0: could not read the config schema from cli/internal/box"); process.exit(0); }
const wild = (s) => s === "*" || /^[A-Z][A-Z0-9_]*$/.test(s) || /^\d+$/.test(s);

// node: {go: "Type"} | {opt: schema} | {any: true}; step returns the child node, or null for "no such key"
function step(node, key) {
  if (node.any) return node;
  if (node.opt) {
    const props = node.opt.properties ?? (node.opt.type === undefined || node.opt.type === "object" ? null : undefined);
    if (props === undefined) return null;          // a scalar has no keys
    if (props === null) return { any: true };      // an object without its properties listed
    if (wild(key)) return { any: true };
    return props[key] ? { opt: props[key] } : null;
  }
  let t = node.go.replace(/^\*/, "");
  if (t.startsWith("[]")) {                         // a list: an index, or (in a path) straight to the item
    t = t.slice(2);
    const named = t.match(/^Named\[(.*)\]$/);
    if (named) {
      if (node.isExtensions) {
        const m = manifests[key];
        return m ? { opt: { type: "object", properties: m.options ?? {} } } : { any: true };
      }
      return { go: named[1] };                       // a Named collection: any name, its value's type
    }
    return /^\d+$|^$/.test(key) ? { go: t } : step({ go: t }, key);
  }
  const fields = structs[t];
  if (!fields) return null;
  if (wild(key)) return { any: true };
  if (!(key in fields)) return null;
  const child = { go: fields[key] };
  if (t === "Config" && key === "extensions") child.isExtensions = true;
  return child;
}
function checkPath(path) { // returns the first bad prefix, or ""
  let node = { go: "Config" };
  for (let i = 0; i < path.length; i++) {
    node = step(node, path[i]);
    if (!node) return path.slice(0, i + 1).join(".");
  }
  return "";
}
// a scalar root key (harness, a string) has no key under it: `harness.files_list` is an operation's name, not a path
const topKeys = Object.keys(structs.Config).filter((k) => !/^\*?(string|bool|u?int\d*|float\d+)$/.test(structs.Config[k]));
const spanRe = new RegExp(`^(${topKeys.join("|")})((\\.[A-Za-z0-9_*-]+)|(\\[[^\\]]*\\]))+$`);
for (const [file, text] of Object.entries(texts)) {
  const lines = text.split("\n");
  let fence = null, block = [], start = 0;
  lines.forEach((line, i) => {
    const f = line.match(/^[ \t]*```(\S*)/);
    if (f) {
      if (fence === null) { fence = f[1]; block = []; start = i + 2; return; }
      if (/^jsonc?$/.test(fence)) checkBlock(file, start, block.join("\n"));
      fence = null; return;
    }
    if (fence !== null) { block.push(line); return; }
    for (const m of line.matchAll(/`([^`\s]+)`/g)) {
      if (!spanRe.test(m[1])) continue;
      const path = m[1].replace(/\[[^\]]*\]/g, "").split(".");
      const bad = checkPath(path);
      if (bad) problems.push(`${file}:${i + 1}: \`${m[1]}\`: the config has no key ${bad}`);
    }
  });
}
function checkBlock(file, line, src) {
  const clean = src.replace(/^\s*\/\/.*$/gm, "").replace(/^\s*\.\.\.\s*,?\s*$/gm, "").replace(/,(\s*[}\]])/g, "$1").trim();
  let doc;
  for (const t of [clean, `{${clean.replace(/,\s*$/, "")}}`]) { try { doc = JSON.parse(t); break; } catch { /* next */ } }
  if (!doc || typeof doc !== "object" || Array.isArray(doc)) return;
  const keys = Object.keys(doc);
  if (!keys.some((k) => topKeys.includes(k)) || keys.some((k) => ["id", "provides", "options", "version"].includes(k))) return;
  const seen = new Set();
  const visit = (v, path) => {
    if (Array.isArray(v)) { v.forEach((x) => visit(x, [...path, "0"])); return; }
    if (!v || typeof v !== "object") return;
    for (const k of Object.keys(v)) {
      const bad = checkPath([...path, k]);
      if (bad) { if (!seen.has(bad)) problems.push(`${file}:${line}: the config block has the key ${bad}, the config has not`); seen.add(bad); continue; }
      visit(v[k], [...path, k]);
    }
  };
  visit(doc, []);
}
// a role's model: extensions.<harness>.models.roles.<role> is checked by the manifests; Roles keeps the manifests honest
const roles = goRoles[1].match(/"[a-z]+"/g).map((s) => s.slice(1, -1));
for (const [id, m] of Object.entries(manifests)) {
  const r = m.options?.models?.properties?.roles?.properties;
  if (r && Object.keys(r).sort().join() !== [...roles].sort().join())
    problems.push(`extensions/${id}/extension.json:0: models.roles is not the roles ${roles.join(" ")}`);
}
console.log(problems.join("\n"));
