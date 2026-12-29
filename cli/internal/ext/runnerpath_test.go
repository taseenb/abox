package ext

import (
	"path/filepath"
	"strings"
	"testing"
)

// within: path is dir or under it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// abox's runner and its Node are readable in every unit kind that runs an entry; an emptied or hidden path only when
// bound back read-only.
func TestTheRunnerIsReadableInEveryUnit(t *testing.T) {
	m, s := helloSandbox(t, "")
	check := s
	check.Check = true
	files := []string{RunnerScript(s.P.Tree), NodeBin(s.P.Tree), filepath.Join(s.Tree, "main.ts")}
	for _, c := range []struct {
		name  string
		props []string
	}{
		{"op", s.lines(m, "abox-op-hello_x.y-0.service", false, true, true)},
		{"service (own)", s.lines(m, "abox-hello.service", false, false, true)},
		{"service (root)", s.lines(m, "abox-hello.service", true, false, false)},
		{"check", SandboxProfile(m, check)},
		{"hook", SandboxProfile(m, s)},
		{"export check", m.ImportProperties("abox-exports-hello_1-1.service", s, 30)},
	} {
		words := func(key string) []string {
			var out []string
			for _, w := range strings.Fields(prop(c.props, key)) {
				out = append(out, strings.TrimSuffix(strings.TrimPrefix(w, "-"), ":ro"))
			}
			return out
		}
		for _, f := range files {
			bound := false
			for _, d := range words("BindReadOnlyPaths") {
				bound = bound || within(f, d)
			}
			for _, key := range []string{"TemporaryFileSystem", "InaccessiblePaths"} {
				for _, d := range words(key) {
					if within(f, d) && !bound {
						t.Errorf("%s: %s is under %s=%s", c.name, f, key, d)
					}
				}
			}
		}
	}
}
