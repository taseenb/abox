package extcmd

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func validateRun(t *testing.T, parent string, args ...string) (int, string, string) {
	t.Helper()
	return validateIn(t, map[string]string{"ABOX_ROOT": t.TempDir()}, parent, args...)
}

func validateIn(t *testing.T, env map[string]string, parent string, args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(env)
	// no Node here: exports and page TypeScript are the box's to check (exports_test.go runs them)
	h.Runner.On("node").Fails(fmt.Errorf("%w: node", sys.ErrNotFound))
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, append([]string{"ext", "validate"}, args...)...)
	return code, strings.ReplaceAll(h.Out.String(), parent, "<DIR>"), strings.ReplaceAll(h.Err.String(), parent, "<DIR>")
}

func validFolder(t *testing.T) (parent, dir string) {
	t.Helper()
	parent = t.TempDir()
	dir = filepath.Join(parent, "hello")
	for name, text := range map[string]string{
		"extension.json": `{
  "id": "hello",
  "version": "1.2.0",
  "name": "Hello",
  "description": "A greeting for the agents.",
  "icon": "icon.png",
  "requires": ["docker"],
  "files": [{"source": "files/greeting.txt", "target": "~/.config/hello/greeting.txt", "mode": "0644"}]
}
`,
		"files/greeting.txt": "hello\n",
		"icon.png":           string(ext.PlaceholderIcon()),
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return parent, dir
}

func TestValidateChecksAFolderAnywhere(t *testing.T) {
	t.Parallel()
	parent, dir := validFolder(t)
	code, out, errOut := validateRun(t, parent, dir)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	clitest.Golden(t, "validate-ok.txt", out)
	code, out, _ = validateRun(t, parent, "--json", dir)
	if code != 0 {
		t.Fatalf("--json: exit %d", code)
	}
	clitest.Golden(t, "validate-ok.json", out)
}

func TestValidateSaysEachProblemAndExits1(t *testing.T) {
	t.Parallel()
	parent, dir := validFolder(t)
	manifest := filepath.Join(dir, "extension.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.NewReplacer(`"1.2.0"`, `"1.2"`, `~/.config/hello/`, `~/.ssh/`).Replace(string(data))
	if err := os.WriteFile(manifest, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("greeting.txt", filepath.Join(dir, "files", "again.txt")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := validateRun(t, parent, dir)
	if code != 1 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	clitest.Golden(t, "validate-problems.txt", out)
	code, out, _ = validateRun(t, parent, "--json", dir)
	if code != 1 {
		t.Fatalf("--json: exit %d", code)
	}
	clitest.Golden(t, "validate-problems.json", out)
}

// Each decode problem a line, at its line and column.
func TestValidateSaysEachDecodeProblemAtItsLine(t *testing.T) {
	t.Parallel()
	parent, dir := validFolder(t)
	manifest := filepath.Join(dir, "extension.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.NewReplacer(`"requires"`, `"require"`, `"mode"`, `"mdoe"`).Replace(string(data))
	if err := os.WriteFile(manifest, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := validateRun(t, parent, dir)
	if code != 1 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	clitest.Golden(t, "validate-decode.txt", out)
}

func TestValidateRefusesAFolderWithoutAManifest(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	if err := os.WriteFile(filepath.Join(parent, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := validateRun(t, parent, parent)
	if code != 1 || out != "<DIR> has no extension.json in its top folder\n" {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if code, out, _ := validateRun(t, parent, filepath.Join(parent, "nothing")); code != 1 || !strings.Contains(out, "<DIR>/nothing is not a folder or a zip") {
		t.Errorf("no such path: exit %d:\n%s", code, out)
	}
	if code, _, errOut := validateRun(t, parent); code != 2 || !strings.Contains(errOut, "ext validate takes an extension's folder or zip") {
		t.Errorf("no folder: exit %d, %q", code, errOut)
	}
}

const ownNote = "whether its id is one of abox's own extensions': checked when it is added"

// a zip is read as the box does (exttree.FromZip steps into its one top folder)
func TestValidateChecksAZip(t *testing.T) {
	t.Parallel()
	parent, dir := validFolder(t)
	file := filepath.Join(parent, "hello.zip")
	writeZip(t, file, dir, "hello-1.2.0/")
	code, out, errOut := validateRun(t, parent, file)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q:\n%s", code, errOut, out)
	}
	clitest.Golden(t, "validate-ok.txt", out)

	bad := filepath.Join(parent, "bad.zip")
	f, err := os.Create(bad)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	if _, err := w.Create("../extension.json"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if code, out, _ := validateRun(t, parent, bad); code != 1 || !strings.Contains(out, "../extension.json") {
		t.Errorf("a zip that climbs out: exit %d:\n%s", code, out)
	}
}

func writeZip(t *testing.T, file, dir, top string) {
	t.Helper()
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	err = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out, err := w.Create(top + filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		_, err = out.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateKnowsAboxsOwnIDsOnABox(t *testing.T) {
	t.Parallel()
	parent, dir := validFolder(t)
	tree := t.TempDir()
	own := filepath.Join(tree, "extensions", "hello")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, "extension.json"), []byte(`{"id": "hello", "version": "1.0.0", "name": "H", "description": "d", "icon": "icon.png"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, "icon.png"), ext.PlaceholderIcon(), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := validateIn(t, map[string]string{"ABOX_ROOT": t.TempDir(), "ABOX_SRC": tree}, parent, dir)
	if code != 1 || !strings.Contains(out, `extension hello: <DIR>/hello/extension.json:2:3: id "hello" is abox's own extension's`) || strings.Contains(out, ownNote) {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// `--installed` checks every outside entry with this release's rules, as an upgrade does.
func TestValidateInstalledChecksTheBoxsOutsideEntries(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if code, out, errOut := w.run(nil, "ext", "validate", "--installed"); code != 0 || out != "" {
		t.Fatalf("no outside entry: %d %q %q", code, out, errOut)
	}
	w.installed()
	digest := w.installedDigest()
	if code, out, errOut := w.run(nil, "ext", "validate", "--installed"); code != 0 || out != "ok outside-hello 1.0.0 "+digest+"\n" {
		t.Fatalf("installed: %d %q %q", code, out, errOut)
	}
	w.write(filepath.Join(w.catalog(), "outside-hello", ext.OutsideTree, "hooks", "up"), "#!/bin/sh\necho changed\n")
	code, out, _ := w.run(nil, "ext", "validate", "--installed")
	if code != 1 || !strings.HasPrefix(out, "extension outside-hello: its tree changed since it was approved (sha256:") || strings.Contains(out, "ok ") {
		t.Errorf("changed: %d\n%s", code, out)
	}
	code, out, _ = w.run(nil, "ext", "validate", "--installed", "--json")
	var v ext.OutsideValidation
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 1 || v.OK || len(v.Extensions) != 1 ||
		v.Extensions[0].ID != "outside-hello" || v.Extensions[0].Version != "1.0.0" || v.Extensions[0].Digest != digest ||
		len(v.Extensions[0].Problems) != 1 {
		t.Errorf("json: %d %v %+v\n%s", code, err, v, out)
	}
	if code, _, errOut := w.run(nil, "ext", "validate", "--installed", "some/dir"); code != 2 || !strings.Contains(errOut, "--installed takes no PATH") {
		t.Errorf("--installed with a PATH: %d %q", code, errOut)
	}
}

// A page operation the admin helper lacks is validate's problem.
func TestValidateNamesAPagesUnknownOperation(t *testing.T) {
	t.Parallel()
	parent, dir := validFolder(t)
	manifest := filepath.Join(dir, "extension.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	withPage := strings.Replace(string(data), `"requires": ["docker"],`, `"requires": ["docker"],
  "web": { "ops": ["auth.status", "auth.nope"] },`, 1)
	if err := os.WriteFile(manifest, []byte(withPage), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("<!doctype html>\n<title>Hello</title>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := validateRun(t, parent, dir)
	if code != 1 || errOut != "" || !strings.HasPrefix(out, "extension hello: web.ops: auth.nope is not an operation of this abox's admin helper\nnote: ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// --show prints, offline, the risk, the consent (no plan), units, page and the stand-ins; one golden per first-party
// extension, github's also as JSON. Digests are masked: ext-digests.json pins them.
func TestValidateShowIsOffline(t *testing.T) {
	t.Parallel()
	digest := regexp.MustCompile(`sha256:[0-9a-f]{64}|\b[0-9a-f]{64}\b`)
	extensions := filepath.Join("..", "..", "..", "..", "extensions")
	run := func(args ...string) string {
		t.Helper()
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
		reg := cli.NewRegistry()
		Register(reg, nil)
		h.Runner.On("node").Fails(fmt.Errorf("%w: node", sys.ErrNotFound))
		code := h.Run(reg, append([]string{"ext", "validate", "--show"}, args...)...)
		if code != 0 || h.Err.String() != "" {
			t.Fatalf("%q: exit %d, %q", args, code, h.Err.String())
		}
		if calls := slices.DeleteFunc(h.Runner.Calls(), func(c string) bool { return strings.HasPrefix(c, "node ") }); len(calls) != 0 {
			t.Errorf("%q ran commands: %q", args, calls)
		}
		return digest.ReplaceAllString(h.Out.String(), "<DIGEST>")
	}
	for _, id := range []string{"docker", "github", "hindsight", "mise"} {
		out := run(filepath.Join(extensions, id))
		if !strings.HasPrefix(out, "ok "+id+" ") {
			t.Errorf("%s: %q", id, out[:min(len(out), 80)])
		}
		clitest.Golden(t, "validate-show-"+id+".txt", out)
	}
	out := run("--json", filepath.Join(extensions, "github"))
	var shown Shown
	if err := json.Unmarshal([]byte(out), &shown); err != nil || !shown.OK || shown.Page == nil || len(shown.Units) == 0 {
		t.Fatalf("the JSON: %v: %+v", err, shown.Page)
	}
	if i := shown.Consent.Icon; i == nil || i.Path != "icon.png" || i.Data != "" { // No data URL
		t.Errorf("the icon: %+v", i)
	}
	clitest.Golden(t, "validate-show.json", out)

	// a problem prints as plain validate does
	parent, dir := validFolder(t)
	if err := os.WriteFile(filepath.Join(dir, "extension.json"), []byte(`{"id": "hello"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := validateRun(t, parent, "--show", dir); code != 1 || strings.Contains(out, "== risk") || out == "" {
		t.Errorf("a problem: exit %d, %q", code, out)
	}
}

// A missing path: its one problem and no note.
func TestValidateOfNothingSaysOneLine(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	code, out, errOut := validateRun(t, parent, filepath.Join(parent, "nothere"))
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	clitest.Golden(t, "validate-missing.txt", out+errOut)
}
