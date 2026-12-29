package ext

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Pinned musl builds per architecture: the extension's tool (a download with no target), root's under
// /opt/abox/tools/mise/PINS (the first 12 hex digits of its pins' sha256), first on the agents' PATH.
func TestTheMiseExtensionPinsItsBinaryAndPreparesEachRepository(t *testing.T) {
	cat, problems := Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"), OriginAbox)
	if problems != nil {
		t.Fatalf("the shipped catalog has problems:\n%s", strings.Join(problems, "\n"))
	}
	m := cat["mise"]
	if m == nil {
		t.Fatal("no mise in the catalog")
	}
	const v = "2026.10.25"
	want := File{
		URL: map[string]string{
			"amd64": "https://github.com/jdx/mise/releases/download/v" + v + "/mise-v" + v + "-linux-x64-musl",
			"arm64": "https://github.com/jdx/mise/releases/download/v" + v + "/mise-v" + v + "-linux-arm64-musl",
		},
		SHA256: map[string]string{
			"amd64": "9ab24871281d46383d13a1ad4334fd7a707be033f08d5005c928a2db8601f34b",
			"arm64": "561db7a5003f2c4fd89c20244d320099857ecff0d19e9438bfaa856156dec797",
		},
		Target: "/opt/abox/tools/mise/cbfbfa0185c3/mise",
		Mode:   "0755",
	}
	if len(m.Files) != 1 || !reflect.DeepEqual(m.Files[0], want) {
		t.Errorf("files: %+v", m.Files)
	}
	if m.Agents == nil || !reflect.DeepEqual(m.Agents.Path, []string{"/opt/abox/tools/mise/cbfbfa0185c3", "~/.local/share/mise/shims"}) {
		t.Fatalf("agents: %+v", m.Agents)
	}
	if got := m.Agents.Env; !reflect.DeepEqual(got, map[string]string{
		"MISE_TRUSTED_CONFIG_PATHS":                "{{agents.home}}/workspace:{{agents.home}}/work",
		"MISE_IDIOMATIC_VERSION_FILE_ENABLE_TOOLS": "node,python,ruby,go,java,bun",
		"MISE_HIDE_UPDATE_WARNING":                 "1",
	}) {
		t.Errorf("agents.env: %v", got)
	}
	if m.Repo == nil || !reflect.DeepEqual(m.Repo.Prepare, []string{"mise install"}) {
		t.Errorf("repo: %+v", m.Repo)
	}
	if m.Data == nil || !reflect.DeepEqual(m.Data.Dirs, []string{"~/.local/share/mise"}) {
		t.Errorf("data: %+v", m.Data)
	}
}

// A target-less download is the tool: under its tools folder in a folder named after its pins, 0755, first on the
// agents' PATH; a recorded manifest parses the same.
func TestADownloadWithNoTargetIsTheExtensionsTool(t *testing.T) {
	data := []byte(`{"id": "tt", "version": "1.0.0", "name": "TT", "description": "A tool.",
  "files": [{"url": {"amd64": "https://example.org/t-x64", "arm64": "https://example.org/t-arm64"},
    "sha256": {"amd64": "` + strings.Repeat("a", 64) + `", "arm64": "` + strings.Repeat("b", 64) + `"}}],
  "agents": {"path": ["~/.local/bin"]}}`)
	m, err := Parse(data, "tt")
	if err != nil {
		t.Fatal(err)
	}
	if problems := m.Check("tt", func(string) bool { return true }); problems != nil {
		t.Fatal(problems)
	}
	const dir = "/opt/abox/tools/tt/a0f9ac004eb1" // printf "amd64 a…\narm64 b…\n" | sha256sum | cut -c1-12
	if f := m.Files[0]; f.Target != dir+"/tt" || f.Mode != "0755" {
		t.Errorf("the tool: %+v", f)
	}
	if !reflect.DeepEqual(m.Agents.Path, []string{dir, "~/.local/bin"}) {
		t.Errorf("the agents' path: %q", m.Agents.Path)
	}
	canonical, err := m.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(canonical, "")
	if err != nil || !reflect.DeepEqual(again.Files, m.Files) || !reflect.DeepEqual(again.Agents.Path, m.Agents.Path) {
		t.Errorf("the recorded manifest: %+v %v", again, err)
	}
}
