package extflow_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	_ "github.com/taseenb/abox/cli/internal/ops" // the admin helper's catalog: the page rules read it
)

func TestTheConsentShowsThePage(t *testing.T) {
	files := map[string][]byte{
		ext.ManifestFile: []byte(`{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "A page.", "icon": "icon.png",
  "ops": {"greet": {"summary": "Say hello", "run": ["{{node}}", "{{ext.dir}}/ops/greet.ts"], "write": true, "sensitive": true}},
  "web": {"ops": ["auth.status", "hello.greet"]}}`),
		"ops/greet.ts":   []byte("process.stdout.write('{}');\n"),
		"web/index.html": []byte("<!doctype html>\n<title>Hello</title>\n"),
		"icon.png":       ext.PlaceholderIcon(),
	}
	m, problems := ext.LoadOutside(ext.FilesReader("/x/hello", files), "/x/hello", nil)
	if problems != nil {
		t.Fatal(problems)
	}
	c := extflow.ConsentOf(m, files, extflow.ConsentSource{Kind: "dir", Location: "hello"}, "", nil, nil)
	if p := c.Page; p == nil || !slices.Equal(p.Ops, []string{"auth.status", "hello.greet"}) ||
		!slices.Equal(p.Sensitive, []string{"hello.greet"}) {
		t.Fatalf("page: %+v", c.Page)
	}
	if c.Risk.Level != ext.RiskElevated {
		t.Errorf("risk: %+v", c.Risk)
	}
	var out bytes.Buffer
	extflow.DrawConsent(&out, c)
	if want := "Page     a web page in Settings, sandboxed: it may ask the admin helper auth.status, hello.greet " +
		"(of a fresh login: hello.greet)\n"; !strings.Contains(out.String(), want) {
		t.Errorf("the consent lacks %q:\n%s", want, out.String())
	}
	bare := extflow.ConsentOf(&ext.Manifest{ID: "bare", Version: "1.0.0"}, nil, extflow.ConsentSource{Kind: "dir", Location: "bare"}, "", nil, nil)
	if bare.Page != nil {
		t.Errorf("a tree with no page: %+v", bare.Page)
	}
}
