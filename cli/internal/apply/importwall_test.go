package apply

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// On a box, a plugin import runs as the agents through a transient unit behind the wall of the harness
// whose folder holds the file (its own folder open, the other harness's shut), a staged file behind every harness's,
// bounded by the unit's own RuntimeMaxSec=; the file is the last argument. It runs in
// that harness's group, as its unit does (the agents' group supplementary); a staged file in the agents'.
func TestAPluginImportIsWalled(t *testing.T) {
	w := newWorld(t, "{}\n")
	if err := os.MkdirAll(w.b.P.Tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo(t), "extensions"), CatalogDir(w.b.P.Tree)); err != nil {
		t.Fatal(err)
	}
	home := w.b.Agents().Home
	ownDir, otherDir := filepath.Join(home, ".config", "opencode"), filepath.Join(home, ".claude")
	theirs := w.b.ImportWall(filepath.Join(ownDir, "plugins", "index.js"))
	staged := w.b.ImportWall(filepath.Join(home, ".hindsight", ".coding-agents.new-1", "index.js"))
	has := func(wall []string, path string) bool { return slices.Contains(wall, "InaccessiblePaths=-"+path) }
	if has(theirs, ownDir) || !has(theirs, otherDir) || !has(staged, ownDir) || !has(staged, otherDir) ||
		theirs[len(theirs)-1] != "TemporaryFileSystem="+w.b.P.Root+"/run/credentials:ro" {
		t.Errorf("OpenCode's plugin's wall: %v\nthe staged one's: %v", theirs, staged)
	}
	if want := HarnessWall(w.b.S.FS, w.b.P, home); !slices.Equal(staged, want) {
		t.Errorf("the staged wall:\n%v\nwant HarnessWall's:\n%v", staged, want)
	}
	if g, s := w.b.ImportGroup(filepath.Join(ownDir, "plugins", "index.js")), w.b.ImportGroup(filepath.Join(home, ".hindsight", "x.js")); g != ext.HarnessGroup("opencode") || s != "" {
		t.Errorf("the groups: OpenCode's plugin's %q, the staged one's %q", g, s)
	}
	// a folder that only starts with a harness's folder's name is not that harness's
	beside := filepath.Join(home, ".config", "opencode-x", "index.js")
	if g, wall := w.b.ImportGroup(beside), w.b.ImportWall(beside); g != "" || !has(wall, ownDir) || !has(wall, otherDir) {
		t.Errorf("a plugin beside OpenCode's folder: the group %q, the wall %v", g, wall)
	}

	run := &systest.FakeRunner{}
	var seen sys.Cmd
	run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result { seen = c; return sys.Result{Stdout: []byte("ext-oc\n")} })
	w.b.S.Runner = run
	w.env["ABOX_TEST"] = ""
	file := filepath.Join(ownDir, "plugins", "index.js")
	h := &Harness{Box: w.b}
	if id, err := h.ImportAsAgents(file); err != nil || id != "ext-oc" {
		t.Fatalf("%q %v", id, err)
	}
	args := strings.Join(seen.Args, " ")
	for _, want := range []string{"--wait --pipe", "--uid=abox-agent --gid=abox-harness-opencode", "-p SupplementaryGroups=abox-agent",
		"-p RuntimeMaxSec=60", "-p NoNewPrivileges=yes", "-p ProtectProc=invisible",
		"-p InaccessiblePaths=-" + otherDir + " ", "--setenv=HOME=" + home, "-- " + ext.NodeBin(w.b.P.Tree) + " --input-type=module"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in: %s", want, args)
		}
	}
	if strings.Contains(args, "InaccessiblePaths=-"+ownDir+" ") || seen.Args[len(seen.Args)-1] != file || seen.Timeout != PluginImportTimeout+10*time.Second {
		t.Errorf("the import: %s (timeout %s)", args, seen.Timeout)
	}
	stagedFile := filepath.Join(home, ".hindsight", ".coding-agents.new-1", "index.js")
	if _, err := h.ImportAsAgents(stagedFile); err != nil {
		t.Fatal(err)
	}
	if args = strings.Join(seen.Args, " "); !strings.Contains(args, "--uid=abox-agent --gid=abox-agent ") || strings.Contains(args, "SupplementaryGroups") {
		t.Errorf("the staged import: %s", args)
	}

	// no agents' account: refused by name, nothing started
	delete(w.env, "ABOX_AGENT_UID_NUM")
	b := New(w.b.ctx(), w.b.S, w.b.P, false)
	b.LookupAccount = w.b.LookupAccount
	before := len(run.Calls())
	if _, err := b.AsAgentsWalled(time.Second, "", func() []string { return nil }, nil, nil, "true"); err == nil ||
		!strings.Contains(err.Error(), "abox-agent does not exist") || len(run.Calls()) != before {
		t.Errorf("no agents' uid: %v, started %q", err, run.Calls()[before:])
	}
}

// With no catalog to name the harnesses' folders, an import still runs with every
// credential out of sight.
func TestAPluginImportWithNoCatalogStillHidesTheCredentials(t *testing.T) {
	w := newWorld(t, "{}\n")
	file := filepath.Join(w.b.Agents().Home, ".config", "opencode", "plugins", "index.js")
	want := box.CredentialsWall(w.b.P.Root, "")
	if got := w.b.ImportWall(file); len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("no catalog: the wall %v, want the credentials wall %v", got, want)
	}
	if g := w.b.ImportGroup(file); g != "" {
		t.Errorf("no catalog: the group %q, want the agents'", g)
	}
}

// A plugin's import belongs to the harness whose folder holds it
// most closely: a harness of the admin's own with a home inside another's gets its own wall and group, whichever id
// sorts last.
func TestAPluginBelongsToTheInnermostHarness(t *testing.T) {
	outer, inner := "/h/.config/outer", "/h/.config/outer/inner"
	for _, c := range []struct {
		name  string
		homes map[string][]string
		file  string
		want  string
	}{
		{"the inner sorts first", map[string][]string{"a-inner": {inner}, "z-outer": {outer}}, inner + "/plugins/p.js", "a-inner"},
		{"the inner sorts last", map[string][]string{"a-outer": {outer}, "z-inner": {inner}}, inner + "/plugins/p.js", "z-inner"},
		{"the outer's own file", map[string][]string{"a-inner": {inner}, "z-outer": {outer}}, outer + "/p.js", "z-outer"},
		{"a home of its own name", map[string][]string{"a-inner": {inner}, "z-outer": {outer}}, inner, "a-inner"},
		{"a second home", map[string][]string{"a-inner": {"/h/.inner-data", inner}, "z-outer": {outer}}, inner + "/p.js", "a-inner"},
		{"no harness's", map[string][]string{"a-inner": {inner}, "z-outer": {outer}}, "/h/.config/outer-x/p.js", ""},
	} {
		if got := innermostHarness(c.file, c.homes); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
