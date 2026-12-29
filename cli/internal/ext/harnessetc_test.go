package ext

import (
	"strings"
	"testing"
)

// A harness's /etc/abox/ID is its render's whole: no extension declares a file there, and no harness takes a core
// /etc/abox name.
func TestAHarnessConfigFolderIsTheRendersOnly(t *testing.T) {
	harness := func(id string) *Manifest {
		return &Manifest{ID: id, Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {}}}
	}
	cat := Catalog{
		"opencode": harness("opencode"),
		"web":      harness("web"),
		"tool":     {ID: "tool", Origin: OriginAbox, Files: []File{{Target: "/etc/abox/opencode/x.json"}, {Target: "/etc/abox/ext/tool/ok"}}},
		"outside":  {ID: "outside", Files: []File{{Target: "/etc/abox/claude-code/y"}}},
	}
	got := strings.Join(cat.checkHarnessEtc([]string{"claude-code"}), "\n")
	for _, want := range []string{
		"extension web: a harness's id is its folder /etc/abox/web, which is the core's",
		"extension tool: files[0].target /etc/abox/opencode/x.json is in the opencode harness's config folder",
		"extension outside: files[0].target /etc/abox/claude-code/y is in the claude-code harness's config folder",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "ext/tool/ok") || strings.Count(got, "\n") != 2 {
		t.Errorf("too many problems:\n%s", got)
	}
	if p := (Catalog{"opencode": harness("opencode")}).checkHarnessEtc(nil); p != nil {
		t.Errorf("a clean catalog: %v", p)
	}
}
