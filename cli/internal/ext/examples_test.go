package ext

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The examples (examples/NAME): each is an outside author's tree, under the gate. Copied alone (less the author's
// tooling) to a folder outside the repository, each passes ext validate's check (ValidateOutside, what `abox ext
// validate DIR` runs), and plain Node imports its entry, as extmain.ts does. mcp-server's consent shows its MCP server,
// and it names no harness.
func TestTheExamplesStandAloneOutsideTheRepository(t *testing.T) {
	repo, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	manifests, err := filepath.Glob(filepath.Join(repo, "examples", "*", ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range manifests {
		names = append(names, filepath.Base(filepath.Dir(m)))
	}
	// each example, and its id
	want := map[string]string{"hello-world": "hello", "mcp-server": "mcp-server", "page-op": "page-op"}
	if !slices.Equal(names, slices.Sorted(maps.Keys(want))) {
		t.Fatalf("examples/ holds %q, the test knows %q", names, slices.Sorted(maps.Keys(want)))
	}
	node := ""
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			copyExample(t, filepath.Join(repo, "examples", name), dir)
			v := ValidateOutside(osReader(), dir, nil)
			if !v.OK || v.ID != want[name] || len(v.Problems) != 0 {
				t.Fatalf("ext validate %s (a copy alone): ok %v, id %q, %q", dir, v.OK, v.ID, v.Problems)
			}
			m, problems := LoadOutside(osReader(), dir, nil)
			if m == nil || len(problems) != 0 {
				t.Fatalf("load %s: %q", dir, problems)
			}
			risk := m.Risk(BinaryContracts())
			line := "an MCP server mcp-server for the agents (mcp/server.ts): code the agents' harness runs, as the agents"
			hasLine := slices.ContainsFunc(risk.Reasons, func(r RiskReason) bool {
				return strings.HasPrefix(r.Text, line) && r.Level == RiskElevated
			})
			if hasLine != (name == "mcp-server") {
				t.Errorf("%s's consent: the MCP server's line %v, want %v: %+v", name, hasLine, name == "mcp-server", risk.Reasons)
			}
			if name == "mcp-server" {
				data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
				if err != nil {
					t.Fatal(err)
				}
				if len(m.Harness) != 0 || len(m.AllPlugins()) != 0 || bytes.Contains(bytes.ToLower(data), []byte("claude")) ||
					bytes.Contains(bytes.ToLower(data), []byte("opencode")) {
					t.Errorf("mcp-server names a harness: %s", data)
				}
			}
			modules := treeModules(dir, m)
			if len(modules) == 0 {
				return
			}
			if node == "" {
				node = typeStrippingNode(t)
			}
			loaded := loadWithNode(t, node, dir, modules)
			if exports := loaded[EntryFiles[0]]; !slices.Contains(exports, "ops") {
				t.Errorf("plain node loaded %s's %s with the exports %q, want ops", name, EntryFiles[0], exports)
			}
		})
	}
}

// copyExample copies an example's files less the author's tooling (ext.AuthorTooling): what `abox ext add` takes.
func copyExample(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil || AuthorTooling(filepath.ToSlash(rel)) || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(to, rel)), 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// examples/page-op/test/kit/ is what `abox ext init --page` writes into test/kit/ (TestTheStubShipsWithThePageTemplate):
// the kit's stub and abox.js, byte copies (scripts/dev/kit.mjs writes both).
func TestThePageExampleCarriesTheStub(t *testing.T) {
	files, err := Init{Page: true}.Files("hello", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	written := map[string][]byte{}
	for _, f := range files {
		written[f.Path] = f.Data
	}
	for _, name := range PageTestKit {
		example, err := os.ReadFile(filepath.Join(repoRoot, "examples", "page-op", "test", "kit", name))
		if err != nil || !bytes.Equal(example, written["test/kit/"+name]) {
			t.Errorf("examples/page-op/test/kit/%s is not ext init --page's (%v): run node scripts/dev/kit.mjs", name, err)
		}
	}
}
