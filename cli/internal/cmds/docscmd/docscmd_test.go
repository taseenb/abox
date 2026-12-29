package docscmd_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/docscmd"
	"github.com/taseenb/abox/cli/internal/remote"
)

// fakePrefix makes PREFIX/bin/abox and, with site, a docs site; a secret sits next to it, outside.
func fakePrefix(t *testing.T, site bool) string {
	t.Helper()
	prefix := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(prefix, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("bin/abox", "")
	write("share/abox/secret.txt", "SECRET")
	if site {
		write("share/abox/docs/index.html", "<html>the index</html>")
		write("share/abox/docs/guide/index.html", "<html>a page</html>")
		write("share/abox/docs/_astro/app.css", "body{}")
		write("share/abox/docs/bare/file.txt", "x")
	}
	return prefix
}

type run struct {
	h      *clitest.Harness
	cancel context.CancelFunc
	done   chan int
}

func start(t *testing.T, prefix string, tty bool, answers []string, args ...string) *run {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_OPEN": "testopen", "HOME": t.TempDir()})
	h.Env.Executable = func() (string, error) { return filepath.Join(prefix, "bin", "abox"), nil }
	h.Env.InTTY = tty
	h.Prompt.Answers = answers
	h.Runner.On("testopen")
	reg := cli.NewRegistry()
	docscmd.Register(reg)
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{h: h, cancel: cancel, done: make(chan int, 1)}
	go func() { r.done <- h.RunContext(ctx, reg, append([]string{"docs"}, args...)...) }()
	t.Cleanup(func() { r.stop(t) })
	return r
}

var addr = regexp.MustCompile(`http://127\.0\.0\.1:\d+/docs/`)

func (r *run) url(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(r.h.Err.String(), "serving the docs on") {
			return addr.FindString(r.h.Err.String())
		}
		select {
		case code := <-r.done:
			r.done <- code
			t.Fatalf("docs ended (exit %d): %s", code, r.h.Err.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("docs did not start serving: %s", r.h.Err.String())
	return ""
}

func (r *run) stop(t *testing.T) int {
	r.cancel()
	select {
	case code := <-r.done:
		r.done <- code
		return code
	case <-time.After(5 * time.Second):
		t.Fatal("docs did not stop on cancel")
		return -1
	}
}

func get(t *testing.T, method, url string) (int, string, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header.Get("Content-Type"), string(body)
}

func TestAsksAndOpensOnYes(t *testing.T) {
	for _, answer := range []string{"", "y", "YES"} {
		r := start(t, fakePrefix(t, true), true, []string{answer})
		url := r.url(t)
		if len(r.h.Prompt.Questions) != 1 || r.h.Prompt.Questions[0] != "Open the docs in your browser? [Y/n] " {
			t.Fatalf("questions %q", r.h.Prompt.Questions)
		}
		if !r.h.Runner.Called("testopen " + url) {
			t.Fatalf("answer %q: the browser was not opened on %s: %q", answer, url, r.h.Runner.Calls())
		}
		if code := r.stop(t); code != 0 {
			t.Fatalf("exit %d: %s", code, r.h.Err.String())
		}
	}
}

func TestNoDoesNotOpen(t *testing.T) {
	r := start(t, fakePrefix(t, true), true, []string{"n"})
	url := r.url(t)
	if r.h.Runner.Called("testopen") {
		t.Fatalf("opened on no: %q", r.h.Runner.Calls())
	}
	if !strings.Contains(r.h.Err.String(), "open "+url+" in your browser") {
		t.Fatalf("stderr %q", r.h.Err.String())
	}
}

func TestPrintServesWithoutAsking(t *testing.T) {
	r := start(t, fakePrefix(t, true), true, nil, "--print")
	url := r.url(t)
	if len(r.h.Prompt.Questions) != 0 || r.h.Runner.Called("testopen") {
		t.Fatalf("--print asked or opened: %q %q", r.h.Prompt.Questions, r.h.Runner.Calls())
	}
	if strings.TrimSpace(r.h.Out.String()) != url {
		t.Fatalf("stdout %q, want the address %s", r.h.Out.String(), url)
	}
	if code, _, body := get(t, "GET", url); code != 200 || !strings.Contains(body, "the index") {
		t.Fatalf("index: %d %q", code, body)
	}
}

func TestNoTerminalNoQuestion(t *testing.T) {
	r := start(t, fakePrefix(t, true), false, []string{"y"})
	url := r.url(t)
	if len(r.h.Prompt.Questions) != 0 || r.h.Runner.Called("testopen") {
		t.Fatalf("asked without a terminal: %q %q", r.h.Prompt.Questions, r.h.Runner.Calls())
	}
	if strings.TrimSpace(r.h.Out.String()) != url {
		t.Fatalf("stdout %q", r.h.Out.String())
	}
}

func TestMissingSite(t *testing.T) {
	r := start(t, fakePrefix(t, false), true, []string{"y"})
	select {
	case code := <-r.done:
		r.done <- code
		if code == 0 || !strings.Contains(r.h.Err.String(), "abox update") || !strings.Contains(r.h.Err.String(), remote.DocsDir) {
			t.Fatalf("exit %d, stderr %q", code, r.h.Err.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a missing site did not fail")
	}
}

func TestServedPages(t *testing.T) {
	prefix := fakePrefix(t, true)
	site := filepath.Join(prefix, "share", "abox", "docs")
	if err := os.Symlink(filepath.Join(prefix, "share", "abox", "secret.txt"), filepath.Join(site, "link.txt")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(site)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	srv := httptest.NewServer(docscmd.Handler(root.FS()))
	defer srv.Close()

	if code, typ, body := get(t, "GET", srv.URL+"/"); code != 200 || !strings.HasPrefix(typ, "text/html") || !strings.Contains(body, "the index") {
		t.Fatalf("index: %d %q %q", code, typ, body)
	}
	if code, _, _ := get(t, "GET", srv.URL+"/guide/"); code != 404 {
		t.Fatalf("a page outside /docs/: %d", code)
	}
	if code, _, body := get(t, "GET", srv.URL+"/docs/guide/"); code != 200 || !strings.Contains(body, "a page") {
		t.Fatalf("page: %d %q", code, body)
	}
	if code, typ, _ := get(t, "GET", srv.URL+"/docs/_astro/app.css"); code != 200 || !strings.HasPrefix(typ, "text/css") {
		t.Fatalf("css: %d %q", code, typ)
	}
	if code, _, _ := get(t, "HEAD", srv.URL+"/"); code != 200 {
		t.Fatalf("HEAD: %d", code)
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if code, _, _ := get(t, method, srv.URL+"/"); code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: %d", method, code)
		}
	}
	if code, _, _ := get(t, "GET", srv.URL+"/docs/bare/"); code != 404 {
		t.Fatalf("a folder without an index was listed: %d", code)
	}
	if code, _, body := get(t, "GET", srv.URL+"/docs/link.txt"); code == 200 || strings.Contains(body, "SECRET") {
		t.Fatalf("a link out of the site was followed: %d %q", code, body)
	}
	// a raw request line keeps the "..": the handler must refuse it, not clean it into the parent
	for _, p := range []string{"/../secret.txt", "/docs/../secret.txt", "/docs/..%2fsecret.txt", "/docs/guide/../../secret.txt"} {
		req := httptest.NewRequest("GET", "http://x/", nil)
		req.URL.Path = strings.ReplaceAll(p, "%2f", "/")
		req.URL.RawPath = ""
		rec := httptest.NewRecorder()
		docscmd.Handler(root.FS()).ServeHTTP(rec, req)
		if rec.Code == 200 || strings.Contains(rec.Body.String(), "SECRET") {
			t.Fatalf("%s escaped: %d %q", p, rec.Code, rec.Body.String())
		}
	}
}

// On a box the site is not installed: docs says where it is served, exit 2.
func TestOnABoxDocsSaysTheSiteIsTheClients(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "instance.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "HOME": t.TempDir()})
	prefix := fakePrefix(t, true)
	h.Env.Executable = func() (string, error) { return filepath.Join(prefix, "bin", "abox"), nil }
	reg := cli.NewRegistry()
	docscmd.Register(reg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	code := h.RunContext(ctx, reg, "docs")
	if want := "the documentation is served on the machine you run abox from. Run abox docs there"; code != 2 ||
		!strings.Contains(h.Err.String(), want) || h.Out.String() != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, h.Out.String(), h.Err.String())
	}
}
