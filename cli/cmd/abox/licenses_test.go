package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const licencesFile = "../../THIRD_PARTY_LICENSES.txt"

var licenceName = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice)(\.(txt|md))?$`)

// The licence texts that ship with the binary are those of the modules it is built from, on every system it is released
// for. ABOX_GOLDEN_UPDATE=1 writes the file, after a change of cli/go.mod.
func TestTheLicencesAreTheModulesOnes(t *testing.T) {
	dirs := map[string]string{}
	for _, goos := range []string{"darwin", "linux"} {
		cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list for %s: %v", goos, err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if name, dir, ok := strings.Cut(line, "\t"); ok {
				dirs[name] = dir
			}
		}
	}
	names := make([]string, 0, len(dirs))
	for name := range dirs {
		names = append(names, name)
	}
	sort.Strings(names)
	rule := strings.Repeat("-", 60)
	var b strings.Builder
	b.WriteString("Third-party software in the abox binary: the Go modules it is built from, each with its licence. Go itself and its\n" +
		"standard library have the licence of golang.org/x/sys, below.\nWritten by TestTheLicencesAreTheModulesOnes (cli/cmd/abox).\n")
	for _, name := range names {
		entries, err := os.ReadDir(dirs[name])
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range entries {
			if e.IsDir() || !licenceName.MatchString(e.Name()) {
				continue
			}
			text, err := os.ReadFile(filepath.Join(dirs[name], e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			found = true
			fmt.Fprintf(&b, "\n%s (%s)\n%s\n%s\n", name, e.Name(), rule, strings.TrimSpace(strings.ReplaceAll(string(text), "\r\n", "\n")))
		}
		if !found {
			t.Errorf("%s has no licence file: abox cannot ship it", name)
		}
	}
	if !strings.Contains(b.String(), "\ngolang.org/x/sys ") {
		t.Error("golang.org/x/sys is not in the binary any more: name Go's own licence another way")
	}
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(licencesFile, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(licencesFile)
	if err != nil || string(got) != b.String() {
		t.Errorf("cli/THIRD_PARTY_LICENSES.txt is not the modules' licences (%v): ABOX_GOLDEN_UPDATE=1 go test ./cmd/abox -run Licences", err)
	}
}
