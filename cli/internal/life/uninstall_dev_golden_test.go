package life

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// The person's runtime at uninstall:
// the dry run's words, then each run's commands and what is left of root's password folder and Claude Code's policy
// mount point (/etc/claude-code, by its literal path), empty and holding a file. -update rewrites the golden.
func TestGoldenUninstallRemovesThePersonsRuntimeAndAnEmptyPolicyMountPoint(t *testing.T) {
	var b strings.Builder
	for _, c := range []struct {
		name         string
		dryRun, held bool
	}{{"dry run", true, false}, {"empty mount point", false, false}, {"mount point holding a file", false, true}} {
		u, p, run := runWorld(t, `,"dev_account":{"name":"abox-dev","marker":"abox-dev-account"}`)
		u.devName, u.Opt.DryRun = "abox-dev", c.dryRun
		releaseCatalogIn(t, p)
		dir, mount := box.DevPasswordDir(p, "opencode"), p.Root+"/etc/claude-code"
		for _, d := range []string{dir, mount} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "password"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if c.held {
			if err := os.WriteFile(filepath.Join(mount, "managed-settings.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := u.devRuntime(); err != nil {
			t.Fatal(err)
		}
		var one strings.Builder
		fmt.Fprintf(&one, "## %s\ncommands:\n", c.name)
		for _, call := range run.Calls() {
			one.WriteString("  " + call + "\n")
		}
		one.WriteString("printed:\n")
		for _, line := range strings.Split(strings.TrimRight(u.S.Out.(interface{ String() string }).String(), "\n"), "\n") {
			if line != "" {
				one.WriteString("  " + line + "\n")
			}
		}
		one.WriteString("left:\n")
		for _, d := range []string{dir, filepath.Join(dir, "password"), mount, filepath.Join(mount, "managed-settings.json")} {
			if _, err := os.Lstat(d); err == nil {
				one.WriteString("  " + d + "\n")
			}
		}
		b.WriteString(strings.ReplaceAll(one.String(), p.Root, "<ROOT>") + "\n")
	}
	clitest.Golden(t, "uninstall-person-runtime.txt", b.String())
}
