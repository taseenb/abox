package ext

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoFile(t *testing.T, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{"..", "..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The client carries the web's own kit, byte for byte (scripts/dev/kit.mjs writes the copies).
func TestThePreviewCarriesTheKit(t *testing.T) {
	for _, name := range PreviewKitFiles {
		got, ok := PreviewKit(name)
		if !ok || !bytes.Equal(got, repoFile(t, "web", "public", "kit", name)) {
			t.Errorf("authoring/kit/%s differs from web/public/kit/%s: run node scripts/dev/kit.mjs", name, name)
		}
	}
	if _, ok := PreviewKit("../preview/host.js"); ok {
		t.Error("PreviewKit serves a file that is not the kit's")
	}
}

// The drift guard: the preview frames a page with the box's own CSP and the UI's own frame sandbox and referrer policy,
// read from their sources.
func TestThePreviewFramesAsTheBoxDoes(t *testing.T) {
	csp := regexp.MustCompile(`export const PAGE_CSP =\s*"([^"]+)"`).FindSubmatch(repoFile(t, "runner", "src", "web", "http.ts"))
	if csp == nil {
		t.Fatal("runner/src/web/http.ts has no PAGE_CSP string")
	}
	if string(csp[1]) != PreviewPageCSP {
		t.Errorf("PreviewPageCSP = %q, the box's PAGE_CSP = %q", PreviewPageCSP, csp[1])
	}
	frame := regexp.MustCompile(`(?s)<iframe\b.*?/>`).Find(repoFile(t, "web", "src", "views", "settings-page.tsx"))
	if frame == nil {
		t.Fatal("web/src/views/settings-page.tsx has no iframe")
	}
	for attr, want := range map[string]string{"sandbox": PreviewSandbox, "referrerPolicy": PreviewReferrer} {
		got := regexp.MustCompile(`\b` + attr + `="([^"]*)"`).FindSubmatch(frame)
		if got == nil || string(got[1]) != want {
			t.Errorf("the UI's frame's %s is %q, the preview's %q", attr, got, want)
		}
	}
	host := string(PreviewHost(&Manifest{ID: "hi", Name: "Hi <there>"}))
	for _, want := range []string{`<iframe id="page" title="Hi &lt;there&gt;" src="/x/hi/" sandbox="allow-scripts allow-forms" referrerpolicy="no-referrer">`,
		`<script src="/preview/host.js" defer>`, `<link rel="stylesheet" href="/kit/abox.css">`} {
		if !strings.Contains(host, want) {
			t.Errorf("the host page lacks %s:\n%s", want, host)
		}
	}
	if strings.Contains(host, "__") {
		t.Errorf("the host page keeps a placeholder:\n%s", host)
	}
}

func TestPreviewAnswers(t *testing.T) {
	got, err := PreviewAnswers([]byte(`{"ext.status": {"extensions": []}, "auth.status": null}`))
	if err != nil || len(got) != 2 || string(got["ext.status"]) != `{"extensions": []}` {
		t.Fatalf("PreviewAnswers = %v, %v", got, err)
	}
	for _, bad := range []string{`[]`, `null`, `{"status": 1}`, `not json`} {
		if _, err := PreviewAnswers([]byte(bad)); err == nil {
			t.Errorf("PreviewAnswers(%s) takes it", bad)
		}
	}
}
