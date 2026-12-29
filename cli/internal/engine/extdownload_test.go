package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	dlAmd64 = "https://example.test/tool-amd64"
	dlArm64 = "https://example.test/tool-arm64"
)

// downloadWorld adds ext-dl (a tool on the agents' PATH); bodies is what each URL serves.
type downloadWorld struct {
	*extWorld
	bodies  map[string]string
	fetched []string
	tool    string
}

func newDownloadWorld(t *testing.T) *downloadWorld {
	t.Helper()
	w := &downloadWorld{extWorld: newExtWorld(t), bodies: map[string]string{dlAmd64: "tool amd64\n", dlArm64: "tool arm64\n"}}
	cat := t.TempDir()
	if out, err := exec.Command("cp", "-R", w.catalog+"/.", cat).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	manifest := fmt.Sprintf(`{
  "id": "ext-dl", "version": "1.0.0", "name": "Download test", "description": "A pinned download.", "icon": "icon.png",
  "files": [{"url": {"amd64": %q, "arm64": %q}, "sha256": {"amd64": %q, "arm64": %q}}]
}`, dlAmd64, dlArm64, sum(w.bodies[dlAmd64]), sum(w.bodies[dlArm64]))
	if err := os.MkdirAll(filepath.Join(cat, "ext-dl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cat, "ext-dl", ext.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	writeIcon(t, filepath.Join(cat, "ext-dl"))
	w.e.Dir = cat
	if err := w.e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	w.e.Arch = "arm64"
	w.e.Fetch = func(url, dest string) error {
		w.fetched = append(w.fetched, url)
		return os.WriteFile(dest, []byte(w.bodies[url]), 0o644)
	}
	// the folder: the first 12 hex digits of the sha256 of its pins, the same for either architecture
	pins := sum(fmt.Sprintf("amd64 %s\narm64 %s\n", sum(w.bodies[dlAmd64]), sum(w.bodies[dlArm64])))[:12]
	w.tool = filepath.Join(w.p.Tree, "tools", "ext-dl", pins, "ext-dl")
	return w
}

const dlConfig = `{"extensions": {"ext-dl": {}}}`

func TestADownloadIsTheBoxsArchitecturesPinAndASecondApplyFetchesNothing(t *testing.T) {
	w := newDownloadWorld(t)
	d := w.desired(dlConfig)
	w.mustApply(d)
	if got := w.read(w.tool); got != "tool arm64\n" {
		t.Errorf("the tool is %q", got)
	}
	if info, err := os.Stat(w.tool); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the tool's mode: %v %v", info, err)
	}
	if !slices.Equal(w.fetched, []string{dlArm64}) {
		t.Errorf("fetched %q", w.fetched)
	}
	inst := w.state()["ext-dl"]
	if !slices.Equal(inst.All().Files, []string{strings.TrimPrefix(w.tool, w.root)}) || inst.All().Agents == nil ||
		!slices.Equal(inst.All().Agents.Path, []string{filepath.Dir(w.tool)}) {
		t.Errorf("recorded %+v", inst.All())
	}
	if !slices.Contains(w.recorded("files", "path"), w.tool) {
		t.Errorf("the global record lacks the tool: %q", w.recorded("files", "path"))
	}
	if entries, _ := os.ReadDir(filepath.Dir(w.tool)); len(entries) != 1 {
		t.Errorf("left beside the tool: %v", entries)
	}

	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Fatalf("a second plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	if len(w.fetched) != 1 {
		t.Errorf("a second apply fetched again: %q", w.fetched)
	}

	if err := os.Remove(w.tool); err != nil {
		t.Fatal(err)
	}
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionUpdate {
		t.Fatalf("plan with the tool missing: %+v %v", changes, err)
	}
	w.mustApply(d)
	if w.read(w.tool) != "tool arm64\n" || len(w.fetched) != 2 {
		t.Errorf("not fetched again: %q", w.fetched)
	}
}

func TestADownloadThatIsNotThePinIsRefusedAndNothingIsInstalled(t *testing.T) {
	w := newDownloadWorld(t)
	w.bodies[dlArm64] = "something else\n"
	err := w.e.Apply(w.desired(dlConfig))
	if err == nil || !strings.Contains(err.Error(), dlArm64+": the download's sha256 is ") ||
		!strings.Contains(err.Error(), ". Nothing was installed") {
		t.Fatalf("err = %v\n%s", err, w.text())
	}
	if entries, _ := os.ReadDir(filepath.Dir(w.tool)); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
	if w.state()["ext-dl"].Status != ext.StatusFailed {
		t.Errorf("status %q", w.state()["ext-dl"].Status)
	}
	if err := os.WriteFile(w.tool, []byte("replaced\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.bodies[dlArm64] = "tool arm64\n"
	w.mustApply(w.desired(dlConfig))
	if w.read(w.tool) != "tool arm64\n" {
		t.Errorf("the tool is not the pin")
	}
}

func TestADownloadForAnotherArchitectureIsFetchedFromItsOwnURL(t *testing.T) {
	w := newDownloadWorld(t)
	w.e.Arch = "amd64"
	w.mustApply(w.desired(dlConfig))
	if w.read(w.tool) != "tool amd64\n" || !slices.Equal(w.fetched, []string{dlAmd64}) {
		t.Errorf("fetched %q", w.fetched)
	}
}

func TestTheDefaultFetchIsTheSessionsHTTP(t *testing.T) {
	w := newDownloadWorld(t)
	w.e.Fetch = nil
	var args []string
	code := "200"
	w.run.On(sys.StubHTTPProgram).Responds(func(c sys.Cmd) sys.Result {
		args = c.Args
		return sys.Result{Stdout: []byte(code + "\n" + w.bodies[c.Args[1]])}
	})
	w.mustApply(w.desired(dlConfig))
	if w.read(w.tool) != "tool arm64\n" {
		t.Errorf("not placed")
	}
	if len(args) < 2 || args[0] != "GET" || args[1] != dlArm64 || !slices.Contains(args, "--follow") || !slices.Contains(args, "--retry") {
		t.Errorf("the request %q", args)
	}

	code = "404"
	if err := os.Remove(w.tool); err != nil {
		t.Fatal(err)
	}
	err := w.e.Apply(w.desired(dlConfig))
	if err == nil || reason(err) != "extension ext-dl: could not download "+dlArm64+": HTTP 404" {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(w.tool)); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

func TestATargetAlreadyHoldingThePinIsNotFetched(t *testing.T) {
	w := newDownloadWorld(t)
	if err := os.MkdirAll(filepath.Dir(w.tool), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.tool, []byte(w.bodies[dlArm64]), 0o600); err != nil {
		t.Fatal(err)
	}
	w.mustApply(w.desired(dlConfig))
	if len(w.fetched) != 0 {
		t.Errorf("fetched %q", w.fetched)
	}
	if info, err := os.Stat(w.tool); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the tool's mode: %v %v", info, err)
	}
}
