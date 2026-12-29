package ext

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ext validate reads each shipped script's static imports.

func TestTheImportWalkReadsEachForm(t *testing.T) {
	const src = `import a from "./a.ts";
import { b, type B } from '../x.ts';
import * as c from "node:fs";
import "./side.js";
import type { Ext } from "abox:ext";
import type Default from "abox:ext";
export * from "./reexport.ts";
export { d } from "./d.ts";
export type { E } from "abox:ext";
export * as ns from "yaml";
const e = await import("./lazy.ts");
const f = require("lodash");
const g = await import(computed); // not a literal: not read
const h = obj.require("x"); // a method: not read
type T = typeof import("pkg");
const meta = import.meta.url;
export const value = 1;
import x = require("./tsreq");
`
	var got []string
	for _, im := range scanImports(src) {
		s := im.spec
		if im.typeOnly {
			s += " (type)"
		}
		got = append(got, s)
	}
	want := []string{"./a.ts", "../x.ts", "node:fs", "./side.js", "abox:ext (type)", "abox:ext (type)", "./reexport.ts",
		"./d.ts", "abox:ext (type)", "yaml", "./lazy.ts", "lodash", "./tsreq"}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// Comments, strings, template literals and regular expressions hold no import; the code in a template's ${} does.
func TestTheImportWalkSkipsCommentsStringsAndRegexps(t *testing.T) {
	const src = `// import gone from "../../commented.ts";
/* import also from "lodash";
   require("multi-line") */
const s = "import x from '../../in-a-string'";
const q = 'require("nope")';
const re = /import a from "regex"/g;
const half = 10 / 2; const r2 = /["']/.test(s);
const tpl = ` + "`import y from \"../../in-a-template\" ${await import(\"./in-code.ts\")} done`" + `;
const after = require("./after.ts");
`
	var got []string
	for _, im := range scanImports(src) {
		got = append(got, im.spec)
	}
	if want := []string{"./in-code.ts", "./after.ts"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if ims := scanImports(src); len(ims) == 2 && ims[1].line != 9 {
		t.Errorf("the line of ./after.ts: %d, want 9", ims[1].line)
	}
}

func TestTheImportWalksRule(t *testing.T) {
	const src = `import type { Ext } from "abox:ext";
import { listen } from "./contracts/lib/listen.ts";
import { readFile } from "node:fs/promises";
import { client } from "/opt/abox/hello/client/index.js";
import { HostError } from "../../contracts/repo-host@1/types.ts";
import { Ext2 } from "abox:ext";
import YAML from "yaml";
const up = await import("../sibling/x.ts");
`
	got := importProblems("services/api.ts", src)
	want := []string{
		`services/api.ts:5: imports "../../contracts/repo-host@1/types.ts", which leaves the extension's folder.`,
		`services/api.ts:6: imports "abox:ext", which has types only and nothing to load.`,
		`services/api.ts:7: imports "yaml", a package nothing on the box resolves for an extension.`,
	}
	if len(got) != len(want) {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("got %s\nwant %s...", got[i], want[i])
		}
	}
	// ../sibling from services/ stays in the tree; from the root it leaves
	if p := importProblems("main.ts", `import "../sibling/x.ts";`); len(p) != 1 {
		t.Errorf("from the root: %q", p)
	}
}

// ext validate refuses an outside tree whose script leaves its folder, naming the file and the line; the author's
// tooling (test/, a contract's fake.ts and check.ts) is not read.
func TestValidateWalksTheShippedScripts(t *testing.T) {
	files := outsideHello()
	files["services/api.mjs"] = []byte("// a service\nimport { x } from \"../../elsewhere/x.mjs\";\n")
	files["test/api.test.ts"] = []byte("import { test } from \"node:test\";\nimport YAML from \"yaml\";\n")
	files["contracts/trigger@1/fake.ts"] = []byte("import \"../../../outside.ts\";\n")
	files["notes.txt"] = []byte("import x from \"yaml\"\n")
	_, problems := loadOutside(t, files)
	want := `extension hello: services/api.mjs:2: imports "../../elsewhere/x.mjs", which leaves the extension's folder.`
	if len(problems) != 1 || !strings.HasPrefix(problems[0], want) {
		t.Errorf("got\n%s", strings.Join(problems, "\n"))
	}
}

// Every official extension passes the walk (each is a tree an author can copy).
func TestTheOfficialExtensionsPassTheImportWalk(t *testing.T) {
	root := filepath.Join("..", "..", "..", "extensions")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m := &Manifest{ID: e.Name(), Dir: filepath.Join(root, e.Name())}
		if problems := m.checkImports(osReader()); problems != nil {
			t.Errorf("%s:\n%s", e.Name(), strings.Join(problems, "\n"))
		}
	}
}

// No official extension is built for a contract revision other than the registry's, so the release never warns of its
// own.
func TestTheOfficialProvidersAreAtTheRegistrysRevision(t *testing.T) {
	cat, _ := Load(osReader(), filepath.Join("..", "..", "..", "extensions"), OriginAbox)
	for _, id := range cat.IDs() {
		if w := cat[id].Warnings; w != nil {
			t.Errorf("%s: %q", id, w)
		}
	}
}

// An agents' MCP server is placed alone (its run's folder, or its file at the root): an import that stays in the tree
// but leaves that folder is refused, naming the server and the folder. The tree's other scripts keep the tree's rule.
func TestAnMCPServersImportsStayInItsFolder(t *testing.T) {
	files := outsideHello()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"agents": {"path"`,
		`"agents": {"mcp_servers": {"hello-greet": {"run": "mcp/greet/server.mjs"}, "hello-root": {"run": "root.mjs"}}, "path"`, 1))
	files["mcp/greet/server.mjs"] = []byte("import { a } from \"./lib/a.mjs\";\nimport { s } from \"../shared.mjs\";\n")
	files["mcp/greet/lib/a.mjs"] = []byte("export const a = 1;\n")
	files["mcp/shared.mjs"] = []byte("export const s = 1;\n")
	files["root.mjs"] = []byte("import { s } from \"./mcp/shared.mjs\";\n")
	files["services/other.mjs"] = []byte("import { s } from \"../mcp/shared.mjs\";\n")
	_, problems := loadOutside(t, files)
	want := []string{
		`extension hello: mcp/greet/server.mjs:2: imports "../shared.mjs", which leaves mcp/greet/, the only folder placed for the MCP server hello-greet.`,
		`extension hello: root.mjs:1: imports "./mcp/shared.mjs", but the MCP server hello-root is its file alone on the box`,
	}
	if len(problems) != len(want) {
		t.Fatalf("got\n%s", strings.Join(problems, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(problems[i], want[i]) {
			t.Errorf("got %s\nwant %s...", problems[i], want[i])
		}
	}
}
