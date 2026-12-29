package apply

import (
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

func TestRecordVisibility(t *testing.T) {
	w := newWorld(t, "{}\n")
	path := box.RepoVisibilityFile(w.b.P)
	if err := os.MkdirAll(w.b.P.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.b.RecordVisibility(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("nothing found wrote %v", err)
	}
	if err := w.b.RecordVisibility(map[string]string{"o/a": "public"}); err != nil {
		t.Fatal(err)
	}
	if err := w.b.RecordVisibility(map[string]string{"o/b": "private"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v", info, err)
	}
	if got := KnownVisibility(w.b.S.FS, w.b.P); got["o/a"] != "public" || got["o/b"] != "private" || len(got) != 2 {
		t.Errorf("known %v", got)
	}
}

func TestThePlanWarnsOfPublicAndPrivate(t *testing.T) {
	config := func(repos ...string) []byte {
		return []byte(`{"repos": [` + strings.Join(repos, ",") + `]}`)
	}
	repo := func(slug string, enabled bool) string {
		if enabled {
			return `{"slug": "` + slug + `", "base": "main"}`
		}
		return `{"slug": "` + slug + `", "base": "main", "enabled": false}`
	}
	w := newWorld(t, "{}\n")
	if err := os.MkdirAll(w.b.P.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.b.RecordVisibility(map[string]string{"o/pub": "public", "o/priv": "private", "o/off": "public"}); err != nil {
		t.Fatal(err)
	}
	v := w.b.visibilityOf(config(repo("o/pub", true), repo("O/Priv", true)))
	if v == nil || strings.Join(v.Public, ",") != "o/pub" || strings.Join(v.Private, ",") != "O/Priv" {
		t.Fatalf("mixed: %+v", v)
	}
	w.b.PrintPlan(&Plan{Valid: true, Visibility: v})
	want := "abox: warning: " + box.VisibilityWarning + " Public: o/pub; private: O/Priv.\n"
	if w.err.String() != want {
		t.Errorf("mixed: %q", w.err.String())
	}
	for _, c := range [][]byte{
		config(repo("o/priv", true), repo("o/off", false)),
		config(repo("o/priv", true), repo("o/unknown", true)),
	} {
		if v := w.b.visibilityOf(c); v != nil {
			t.Errorf("%s: %+v", c, v)
		}
	}
}
