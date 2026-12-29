package ext_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	_ "github.com/taseenb/abox/cli/internal/ops" // the admin helper's catalog: the page rules read it
	"github.com/taseenb/abox/cli/internal/sys"
)

func helloFiles(t *testing.T, edit func(files map[string][]byte)) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, rel := range []string{"extension.json", "web/index.html", "web/app.js", "icon.png"} {
		data, err := os.ReadFile(filepath.Join("testdata", "pages", "hello", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		files[rel] = data
	}
	if edit != nil {
		edit(files)
	}
	return files
}

func loadHello(t *testing.T, edit func(files map[string][]byte)) (*ext.Manifest, []string) {
	t.Helper()
	return ext.LoadOutside(ext.FilesReader("/x/hello", helloFiles(t, edit)), "/x/hello", nil)
}

func withOps(ops ...string) func(map[string][]byte) {
	return func(files map[string][]byte) {
		quoted := make([]string, len(ops))
		for i, op := range ops {
			quoted[i] = fmt.Sprintf("%q", op)
		}
		files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"ops": ["ext.status"]`,
			`"ops": [`+strings.Join(quoted, ", ")+`]`, 1))
	}
}

func refusedWith(t *testing.T, problems []string, want string) {
	t.Helper()
	if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) }) {
		t.Errorf("no problem says %q: %q", want, problems)
	}
}

// A page is the folder's web/: index.html and the text files beside it, of a few types, 64 at most.
func TestAPageIsItsWebFolder(t *testing.T) {
	m, problems := ext.LoadOutside(sys.OSFS{}, filepath.Join("testdata", "pages", "hello"), nil)
	if problems != nil || m == nil {
		t.Fatalf("hello: %q", problems)
	}
	if !slices.Equal(m.Page, []string{"app.js", "index.html"}) || !slices.Equal(m.PageOps(), []string{"ext.status"}) ||
		!slices.Equal(m.PageTargets(), []string{"/etc/abox/pages/hello/app.js", "/etc/abox/pages/hello/index.html"}) {
		t.Errorf("page %q, ops %q, targets %q", m.Page, m.PageOps(), m.PageTargets())
	}

	_, problems = loadHello(t, func(f map[string][]byte) { f["web/logo.png"] = []byte("\x89PNG\r\n") })
	refusedWith(t, problems, "web/logo.png: a page's files are .html .js .ts .css .svg .json .txt")
	_, problems = loadHello(t, func(f map[string][]byte) { f["web/data.json"] = []byte("{\x00}") })
	refusedWith(t, problems, "web/data.json is not text")
	_, problems = loadHello(t, func(f map[string][]byte) {
		for i := range 63 {
			f[fmt.Sprintf("web/part/%02d.js", i)] = []byte("//\n")
		}
	})
	refusedWith(t, problems, "web/ holds 65 files: a page has 64 at most")
	_, problems = loadHello(t, func(f map[string][]byte) {
		f["web/big.txt"] = []byte(strings.Repeat("a", ext.PageBytesMax))
	})
	refusedWith(t, problems, "web/ is larger than a page may be")
	_, problems = loadHello(t, func(f map[string][]byte) { delete(f, "web/index.html") })
	refusedWith(t, problems, "web/ has no index.html")
	_, problems = loadHello(t, func(f map[string][]byte) { delete(f, "web/index.html"); delete(f, "web/app.js") })
	refusedWith(t, problems, "web.ops: the extension has no page (web/index.html, or page.ts)")
	_, problems = loadHello(t, withOps("Ext.Status", "ext.status", "ext.status"))
	refusedWith(t, problems, `web.ops: "Ext.Status" is not an operation's name`)
	refusedWith(t, problems, "web.ops: ext.status is given twice")

	// a page without web.ops asks nothing, and is still a page
	m, problems = loadHello(t, func(f map[string][]byte) {
		f["extension.json"] = []byte(strings.Replace(string(f["extension.json"]), `,
  "web": { "ops": ["ext.status"] }`, "", 1))
	})
	if problems != nil || !m.HasPage() || len(m.PageOps()) != 0 {
		t.Errorf("a page with no ops: %q, %q", problems, m.Page)
	}
}

// A page asks abox's reads only: no writes (but a harness page's admin tree), no stream, no callback.
func TestAPageAsksReadsOnly(t *testing.T) {
	_, problems := loadHello(t, withOps("ext.add", "config.replace", "secret.import", "prompts.write", "provider.login",
		"auth.set", "journal.follow", "harness.files_write", "harness.files_list", "ext.list", "auth.status", "abox.ask_stream"))
	for _, want := range []string{
		"web.ops: ext.add: a page asks abox's reads only",
		"web.ops: config.replace: a page asks abox's reads only",
		"web.ops: secret.import: a page asks abox's reads only",
		"web.ops: prompts.write: a page asks abox's reads only",
		"web.ops: provider.login: a page asks abox's reads only",
		"web.ops: auth.set: a page asks abox's reads only",
		"web.ops: journal.follow: a streaming operation is not a page's",
		"web.ops: harness.files_write: a page asks abox's reads only",
		"web.ops: abox.ask_stream: a streaming operation is not a page's",
	} {
		refusedWith(t, problems, want)
	}
	if len(problems) != 9 {
		t.Errorf("%d problems, want 9 (ext.list, auth.status and harness.files_list are a page's): %q", len(problems), problems)
	}
	// an unknown core-namespace op is ext validate's to say; another namespace is another extension's
	if _, problems := loadHello(t, withOps("auth.future")); problems != nil {
		t.Errorf("an unknown core operation: %q", problems)
	}
	_, problems = loadHello(t, withOps("future.op"))
	refusedWith(t, problems, "web.ops: future.op is another extension's operation")
}

// A page that may write (an unknown op counts) is elevated; a read-only one adds no reason.
func TestAPagesWritesAreElevated(t *testing.T) {
	m, problems := loadHello(t, nil)
	if problems != nil {
		t.Fatal(problems)
	}
	if r := m.Risk(nil); r.Level != ext.RiskLow || len(r.Reasons) != 0 {
		t.Errorf("a reading page: %+v", r)
	}
	m, problems = loadHello(t, withOps("auth.status", "auth.future"))
	if problems != nil {
		t.Fatal(problems)
	}
	r := m.Risk(nil)
	if r.Level != ext.RiskElevated || len(r.Reasons) != 1 ||
		r.Reasons[0].Text != "a web page that may ask the admin helper: auth.future" {
		t.Errorf("a writing page: %+v", r)
	}
}

// Page scripts may be TypeScript; a one-script page is page.ts or page.js at the root, placed as page.js with a
// generated index.html.
func TestAOneScriptPageIsItsPageScript(t *testing.T) {
	m, problems := loadHello(t, func(f map[string][]byte) { f["web/view.ts"] = []byte("export const n: number = 1;\n") })
	if problems != nil || !slices.Equal(m.Page, []string{"app.js", "index.html", "view.ts"}) {
		t.Fatalf("a .ts in web/: %q %q", problems, m.Page)
	}
	for _, script := range []string{"page.ts", "page.js"} {
		m, problems = loadHello(t, func(f map[string][]byte) {
			delete(f, "web/index.html")
			delete(f, "web/app.js")
			f[script] = []byte("abox.theme();\n")
		})
		if problems != nil || !m.HasPage() || m.PageScript != script || !slices.Equal(m.Page, []string{"index.html", "page.js"}) ||
			!slices.Equal(m.PageTargets(), []string{"/etc/abox/pages/hello/index.html", "/etc/abox/pages/hello/page.js"}) {
			t.Fatalf("%s: %q, script %q, page %q", script, problems, m.PageScript, m.Page)
		}
		if m.PageSource("page.js") != script || m.PageSource("index.html") != "" {
			t.Errorf("%s: sources %q %q", script, m.PageSource("page.js"), m.PageSource("index.html"))
		}
		shell := string(m.PageShell())
		for _, want := range []string{"<title>Hello</title>", `href="/kit/abox.css"`, `src="/kit/abox.js"`, `<main id="page"></main>`,
			`<script type="module" src="page.js"></script>`} {
			if !strings.Contains(shell, want) {
				t.Errorf("the shell lacks %s:\n%s", want, shell)
			}
		}
	}
	if m, _ := loadHello(t, nil); m.PageSource("app.js") != "web/app.js" {
		t.Errorf("web/app.js's source: %q", m.PageSource("app.js"))
	}
	_, problems = loadHello(t, func(f map[string][]byte) { f["page.ts"] = []byte("//\n") })
	refusedWith(t, problems, "page.ts and web/ are both in the folder: a page is one of them")
	_, problems = loadHello(t, func(f map[string][]byte) {
		delete(f, "web/index.html")
		delete(f, "web/app.js")
		f["page.ts"] = []byte("//\n")
		f["page.js"] = []byte("//\n")
	})
	refusedWith(t, problems, "page.ts and page.js are both in the folder's root. Keep one")
}

// A page asks its own ops as ID.NAME, and an id may have dashes (git-lfs): web.ops takes the same names the runner's
// broker does. An op's own name never has a dash.
func TestAPageOpNameTakesADashedID(t *testing.T) {
	for _, name := range []string{"auth.status", "harness.files_list", "my-ext.hello", "git-lfs.fetch_all"} {
		if !ext.IsOpName(name) {
			t.Errorf("%s is refused", name)
		}
	}
	for _, name := range []string{"auth", "Auth.status", "-x.y", "my-ext.he-llo", "x.1y", ".y", "x."} {
		if ext.IsOpName(name) {
			t.Errorf("%s is taken", name)
		}
	}
}

// A tree copied from a Mac with tar holds AppleDouble files (`._NAME`, not text): the catalog skips them, so the page
// and its digest are as without them.
func TestTheCatalogSkipsAppleDoubleFiles(t *testing.T) {
	clean, problems := loadHello(t, nil)
	if problems != nil {
		t.Fatalf("hello: %q", problems)
	}
	apple := func(f map[string][]byte) {
		f["web/._app.js"] = []byte("\x00\x05\x16\x07\x00\x02\x00\x00Mac OS X")
		f["._extension.json"] = []byte("\x00\x05\x16\x07")
	}
	m, problems := loadHello(t, apple)
	if problems != nil || !slices.Equal(m.Page, clean.Page) {
		t.Errorf("with AppleDouble files: %q, page %q", problems, m.Page)
	}
	files := helloFiles(t, apple)
	got, err := ext.TreeDigest(ext.FilesReader("/x/hello", files), "/x/hello")
	want, _ := ext.TreeDigest(ext.FilesReader("/x/hello", helloFiles(t, nil)), "/x/hello")
	if err != nil || got != want {
		t.Errorf("the digest counts AppleDouble files: %s, %v (want %s)", got, err, want)
	}
	v := ext.Validate(ext.FilesReader("/x/hello", files), "/x/hello")
	if !slices.ContainsFunc(v.Notes, func(n string) bool { return strings.Contains(n, "2 macOS AppleDouble files (._NAME) are skipped") }) {
		t.Errorf("validate names no AppleDouble file: %q (problems %q)", v.Notes, v.Problems)
	}
}

// A harness's page may also seal its own subscription provider's key (provider.login, which the web server holds to
// that id); no other write, and no other page.
func TestAHarnesssPageMaySealItsSubscriptionKey(t *testing.T) {
	login, ok := ext.LookupPageOp("provider.login")
	logout, _ := ext.LookupPageOp("provider.logout")
	if !ok || !login.Subscription || logout.Subscription {
		t.Fatalf("the catalog: login %+v, logout %+v", login, logout)
	}
	sub := ext.Provide{Subscription: &ext.Subscription{Provider: "anthropic"}}
	harness := &ext.Manifest{ID: "h1", Origin: ext.OriginAbox, Provides: map[string]ext.Provide{ext.HarnessContract: sub}}
	if why := ext.PageRefusal(harness, login); why != "" || ext.PageSubscription(harness) != "anthropic" {
		t.Errorf("the harness's page: %q", why)
	}
	if why := ext.PageRefusal(harness, logout); why == "" {
		t.Error("provider.logout is still refused")
	}
	for name, m := range map[string]*ext.Manifest{
		"no subscription": {ID: "h2", Origin: ext.OriginAbox, Provides: map[string]ext.Provide{ext.HarnessContract: {}}},
		"outside":         {ID: "h3", Origin: ext.OriginOutside, Provides: map[string]ext.Provide{ext.HarnessContract: sub}},
		"no harness":      {ID: "plain", Origin: ext.OriginAbox},
	} {
		if why := ext.PageRefusal(m, login); why == "" || ext.PageSubscription(m) != "" {
			t.Errorf("%s: provider.login allowed", name)
		}
	}
}

// harness.signin reads a harness's sign-in: only a harness's own page may declare it (the web server holds the
// request's id to the page's own), never another page.
func TestTheSigninIsAHarnesssOwnPages(t *testing.T) {
	signin, ok := ext.LookupPageOp("harness.signin")
	if !ok || !signin.OwnHarness || signin.Write {
		t.Fatalf("the catalog: harness.signin %+v", signin)
	}
	harness := &ext.Manifest{ID: "h1", Origin: ext.OriginAbox, Provides: map[string]ext.Provide{ext.HarnessContract: {}}}
	if why := ext.PageRefusal(harness, signin); why != "" {
		t.Errorf("the harness's page: %q", why)
	}
	for name, m := range map[string]*ext.Manifest{
		"no harness": {ID: "plain", Origin: ext.OriginAbox},
		"outside":    {ID: "o1", Origin: ext.OriginOutside},
	} {
		if why := ext.PageRefusal(m, signin); why != "Only a harness's own page can read its sign-in." {
			t.Errorf("%s: harness.signin allowed (%q)", name, why)
		}
	}
}
