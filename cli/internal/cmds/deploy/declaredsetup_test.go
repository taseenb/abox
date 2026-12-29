package deploy_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An install whose tree adds acme (extsetup's fixture: a repository host that declares a setup), which the box reports
// not connected: the next steps name its setup command; an --option of acme's chose already, so none is named.
func TestTheInstallsNextStepNamesADeclaredSetup(t *testing.T) {
	data, err := os.ReadFile("../../extsetup/testdata/acme/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		flags []string
		want  []string
	}{
		{"asked", nil, []string{"abox acme setup", "abox doctor", "abox web"}},
		{"its option given", []string{"--option", "acme.auth=token"}, []string{"abox doctor", "abox web"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			path := filepath.Join(w.source, "extensions", "acme", "extension.json")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			w.boxIs(ubuntu)
			w.staged()
			w.h.Runner.OnCmd(ssh("install.sh"))
			w.cleaned()
			w.h.Runner.OnCmd(ssh("auth status --json")).Prints(`{"credentials":[{"name":"acme_app_key","owner":"acme","sealed":false,"not_connected":"sudo abox acme setup"}]}`)
			w.h.Runner.OnCmd(ssh("repos list --json")).Prints(`{"repos":["a/b"]}`)
			w.h.Runner.OnCmd(ssh("status --json")).Prints(`{"paused":false}`)
			args := append([]string{"install", "admin@my-box.example", "--source", w.source, "--non-interactive"}, tc.flags...)
			if code := w.run(args...); code != 0 {
				t.Fatalf("exit %d: %s", code, w.h.Err.String())
			}
			_, next, _ := strings.Cut(w.h.Out.String(), "next:\n")
			var got []string
			for _, line := range strings.Split(strings.TrimSpace(next), "\n") {
				cmd, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
				got = append(got, cmd)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("next steps %q, want %q\n%s", got, tc.want, w.h.Out.String())
			}
		})
	}
}
