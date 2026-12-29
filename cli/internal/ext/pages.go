package ext

import (
	"errors"
	"fmt"
	"html"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// An extension's page: web/ (web/index.html), or one script at its root (page.ts or page.js) whose index.html abox
// writes (PageShell). .ts files are stripped of types at placing (PageStripJS). Pages go to /etc/abox/pages/ID/
// (root's, world-readable); the web server serves them sandboxed and the page asks the box only through the UI's
// broker, for the ops web.ops names. Same rules for every extension.

const (
	PageDir      = "web"
	PageIndex    = "index.html"
	PageScriptJS = "page.js"
	PageFilesMax = 64
	PageBytesMax = 1 << 20
	// PagesRoot: where each page goes, PagesRoot/ID/.
	PagesRoot = "/etc/abox/pages"
)

// PageTypes: a page's file types, all text.
var PageTypes = []string{".html", ".js", ".ts", ".css", ".svg", ".json", ".txt"}

// PageScripts: a one-script page's names, in lookup order.
var PageScripts = []string{"page.ts", "page.js"}

// PageStripJS prints the JavaScript of stdin's TypeScript (stripTypeScriptTypes, strip mode: lines and columns stay).
// Non-erasable TypeScript fails with one line, NAME:LINE:COL: message, then the line and a caret
// (runner/test/pagestrip.test.ts guards the shape).
const PageStripJS = `import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
const [name] = process.argv.slice(1);
try {
  process.stdout.write(stripTypeScriptTypes(readFileSync(0, "utf8"), { mode: "strip" }));
} catch (e) {
  const lines = String(e?.stack ?? "").split("\n");
  const line = /^:(\d+)$/.exec(lines[0])?.[1];
  const caret = lines.findIndex((t, i) => i > 0 && /^\s*\^+\s*$/.test(t));
  const at = line ? ":" + line + ":" + (caret > 0 ? lines[caret].indexOf("^") + 1 : 1) : "";
  process.stderr.write(name + at + ": " + (e?.message ?? String(e)) + "\n");
  process.exit(1);
}
`

// PageStripArgs: Node's words stripping stdin's types, under the permission model: no file read, nothing written,
// connected or spawned.
func PageStripArgs(name string) []string {
	return []string{"--no-warnings", "--permission", "--input-type=module", "-e", PageStripJS, name}
}

// PageStripped: rel is a .ts page file stripped at placing.
func PageStripped(rel string) bool { return path.Ext(rel) == ".ts" }

var opNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*\.[a-z][a-z0-9_]*$`)

func IsOpName(name string) bool { return opNamePattern.MatchString(name) }

// Web is what the page may ask of the admin helper: a change to Ops changes the consent, so it is declared.
type Web struct {
	Ops []string `json:"ops" schema:"required"`
}

// PageOp: what the page rules know of an admin operation, told by package ops (SetPageOps), which this package does not
// import.
type PageOp struct {
	Write, Sensitive, Stream, Callback bool
	// Harness: the harness's admin tree (harness.files_*), which a harness's page may ask, writes too
	Harness bool
	// Subscription: a write on a provider by its id (provider.login), which a harness's page may ask for its own
	// subscription provider (the web server holds the request's id to it)
	Subscription bool
	// NoPage: abox's own web UI asks it, an extension's page never
	NoPage bool
	// OwnHarness: a read of a harness by its id (harness.signin), which a harness's page may ask for itself only (the
	// web server holds the request's id to the page's)
	OwnHarness bool
}

var pageOps func(name string) (PageOp, bool)

// SetPageOps gives the page rules the admin helper's catalog.
func SetPageOps(lookup func(name string) (PageOp, bool)) { pageOps = lookup }

// LookupPageOp: the catalog's entry for name; ok false when none.
func LookupPageOp(name string) (PageOp, bool) {
	if pageOps == nil {
		return PageOp{}, false
	}
	return pageOps(name)
}

// PageRefusal: why m's page may not ask op ("" when it may). A page asks abox's reads only: writes are its own
// extension's declared ops; a harness's page may also write the harness's admin tree, and seal its own subscription
// provider's key (PageSubscription). An unknown op is not refused here (ext validate and the web allow-list do).
func PageRefusal(m *Manifest, op PageOp) string {
	switch {
	case op.Callback:
		return "a callback is the web server's own"
	case op.Write && !(op.Harness && IsHarness(m)) && !(op.Subscription && PageSubscription(m) != ""):
		return "a page asks abox's reads only (a write is its own extension's op)"
	case op.Stream:
		return "a streaming operation is not a page's"
	case op.NoPage:
		return "abox's own web UI asks it, never an extension's page (it spends a model outside the run budgets)"
	case op.OwnHarness && !IsHarness(m):
		return "Only a harness's own page can read its sign-in."
	}
	return ""
}

// PageSubscription: the provider whose key m's page may seal (provider.login with that id): a harness's own
// subscription provider, "" for any other page.
func PageSubscription(m *Manifest) string {
	if !IsHarness(m) {
		return ""
	}
	if p := m.HarnessProfile(); p != nil && p.Subscription != nil {
		return p.Subscription.Provider
	}
	return ""
}

// HasPage: the folder has a page.
func (m *Manifest) HasPage() bool { return len(m.Page) > 0 }

// PageOps: the ops its page may ask (web.ops).
func (m *Manifest) PageOps() []string {
	if m.Web == nil {
		return []string{}
	}
	return slices.Clone(m.Web.Ops)
}

// PageWrites: its page's writing ops (an unknown one counts).
func (m *Manifest) PageWrites() []string {
	var out []string
	for _, name := range m.PageOps() {
		if id, opName, _ := strings.Cut(name, "."); id == m.ID {
			if o, ok := m.Ops[opName]; !ok || o.Audited() {
				out = append(out, name)
			}
			continue
		}
		if op, ok := LookupPageOp(name); !ok || op.Write {
			out = append(out, name)
		}
	}
	return out
}

// PageSource: where page file rel is read from: web/REL, the one script for page.js, "" for the generated index.html.
func (m *Manifest) PageSource(rel string) string {
	switch {
	case m.PageScript == "":
		return path.Join(PageDir, rel)
	case rel == PageScriptJS:
		return m.PageScript
	}
	return ""
}

// PageShell: the one-script page's index.html: the kit's CSS and JS, <main id="page">, the script as a module.
func (m *Manifest) PageShell() []byte {
	data, err := authoring.ReadFile("authoring/page/shell.html")
	if err != nil {
		panic(err)
	}
	return []byte(strings.ReplaceAll(string(data), "__NAME__", html.EscapeString(m.Name)))
}

// PageTargets: each page file's place (PagesRoot/ID/REL), in order.
func (m *Manifest) PageTargets() []string {
	var out []string
	for _, rel := range m.Page {
		out = append(out, PagesRoot+"/"+m.ID+"/"+rel)
	}
	return out
}

// applyPage finds m's page: regular text files under web/ of PageTypes, within PageFilesMax and PageBytesMax,
// web/index.html among them. Problems kept for Check.
func (m *Manifest) applyPage(r Reader) {
	var scripts []string
	for _, name := range PageScripts {
		if info, err := r.Lstat(filepath.Join(m.Dir, name)); err == nil {
			if !info.Mode().IsRegular() {
				m.pageProblems = append(m.pageProblems, name+" is not a regular file")
				continue
			}
			scripts = append(scripts, name)
		}
	}
	dir := filepath.Join(m.Dir, PageDir)
	info, err := r.Lstat(dir)
	switch {
	case len(scripts) > 1:
		m.pageProblems = append(m.pageProblems, "page.ts and page.js are both in the folder's root. Keep one of them as the page")
		return
	case len(scripts) == 1 && err == nil:
		m.pageProblems = append(m.pageProblems, scripts[0]+" and web/ are both in the folder: a page is one of them")
		return
	case len(scripts) == 1:
		m.applyPageScript(r, scripts[0])
		return
	case err != nil:
		return
	case !info.IsDir():
		m.pageProblems = append(m.pageProblems, PageDir+" is not a folder (a page is its web/index.html and the files beside it)")
		return
	}
	entries, err := r.ReadTree(dir, sys.TreeLimits{Entries: 4 * PageFilesMax, Bytes: PageBytesMax})
	switch {
	case errors.Is(err, sys.ErrTreeLimit):
		m.pageProblems = append(m.pageProblems, fmt.Sprintf("web/ is larger than a page may be (%d files and %d KiB at most)", PageFilesMax, PageBytesMax>>10))
		return
	case err != nil:
		m.pageProblems = append(m.pageProblems, "web/ cannot be read: "+err.Error())
		return
	}
	var files []string
	for _, e := range entries {
		name := path.Join(PageDir, e.Name)
		switch {
		case e.Mode.IsDir(), AppleDouble(e.Name):
			continue
		case !e.Mode.IsRegular():
			m.pageProblems = append(m.pageProblems, name+" is not a regular file")
			continue
		case !slices.Contains(PageTypes, path.Ext(e.Name)):
			m.pageProblems = append(m.pageProblems, name+": a page's files are "+strings.Join(PageTypes, " "))
			continue
		case !IsText(e.Data):
			m.pageProblems = append(m.pageProblems, name+" is not text (UTF-8 with no NUL)")
			continue
		}
		files = append(files, e.Name)
	}
	if len(files) > PageFilesMax {
		m.pageProblems = append(m.pageProblems, fmt.Sprintf("web/ holds %d files: a page has %d at most", len(files), PageFilesMax))
	}
	if !slices.Contains(files, PageIndex) {
		m.pageProblems = append(m.pageProblems, "web/ has no index.html: a page is its web/index.html")
		return
	}
	slices.Sort(files)
	m.Page = files
}

func (m *Manifest) applyPageScript(r Reader, name string) {
	data, err := r.ReadFile(filepath.Join(m.Dir, name))
	switch {
	case err != nil:
		m.pageProblems = append(m.pageProblems, name+" cannot be read: "+err.Error())
		return
	case len(data) > PageBytesMax:
		m.pageProblems = append(m.pageProblems, fmt.Sprintf("%s is larger than a page may be (%d KiB at most)", name, PageBytesMax>>10))
		return
	case !IsText(data):
		m.pageProblems = append(m.pageProblems, name+" is not text (UTF-8 with no NUL)")
		return
	}
	m.PageScript = name
	m.Page = []string{PageIndex, PageScriptJS}
}

func (m *Manifest) checkPage(p *problems) {
	for _, line := range m.pageProblems {
		p.add("%s", line)
	}
	if m.Web == nil {
		return
	}
	if !m.HasPage() && len(m.pageProblems) == 0 {
		p.add("web.ops: the extension has no page (web/index.html, or page.ts)")
	}
	seen := map[string]bool{}
	for _, name := range m.Web.Ops {
		switch {
		case !IsOpName(name):
			p.add("web.ops: %q is not an operation's name (auth.status)", name)
			continue
		case seen[name]:
			p.add("web.ops: %s is given twice", name)
			continue
		}
		seen[name] = true
		if id, opName, _ := strings.Cut(name, "."); id == m.ID {
			switch o, ok := m.Ops[opName]; {
			case !ok:
				p.add("web.ops: %s is not one of the extension's ops (ops.%s)", name, opName)
			case o.Callback:
				p.add("web.ops: %s is a callback, and only the web server asks a callback", name)
			}
			continue
		} else if core := CoreNamespaces(); core != nil && !slices.Contains(core, id) {
			p.add("web.ops: %s is another extension's operation. A page asks only its own extension's ops (%s.*) and abox's", name, m.ID)
			continue
		}
		if op, ok := LookupPageOp(name); ok {
			if why := PageRefusal(m, op); why != "" {
				p.add("web.ops: %s: %s", name, why)
			}
		}
	}
}
