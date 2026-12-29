package ext

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The outside-tree proof: an official extension that is not a harness stands alone. Each one's shipped files (the
// tracked tree less the author's tooling: what the box gets) are copied by themselves to a folder outside the
// repository. There `ext validate`'s check passes, import walk included (ValidateOutside, what `abox ext validate DIR`
// runs), and plain Node imports its entry and its services' modules as extmain.ts does (`await
// import(pathToFileURL(file))`), with no repository, no node_modules and no loader around it. opencode and claude-code
// obey the one import rule (runner/test/architecture.test.ts) but are not proven here: a harness is the release's, and
// from outside they are refused (TestTheFirstPartyExtensionsAreValidOutsideExtensions).
func TestTheOfficialTreesStandAloneOutsideTheRepository(t *testing.T) {
	node := typeStrippingNode(t)
	repo, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	// the modules each tree's entry and services name: docker and mise ship a manifest alone
	want := map[string][]string{
		"github":    {"main.ts", "src/server.ts"},
		"hindsight": {"compose.ts", "main.ts"},
		"docker":    nil,
		"mise":      nil,
	}
	for _, id := range []string{"github", "hindsight", "docker", "mise"} {
		t.Run(id, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), id)
			copyShipped(t, repo, id, dir)
			if rel, err := filepath.Rel(repo, dir); err != nil || !strings.HasPrefix(rel, "..") {
				t.Fatalf("the copy %s is not outside the repository %s", dir, repo)
			}
			if v := ValidateOutside(osReader(), dir, nil); !v.OK || v.ID != id || len(v.Problems) != 0 {
				t.Fatalf("ext validate %s (a copy alone): %q", dir, v.Problems)
			}
			m, problems := LoadOutside(osReader(), dir, nil)
			if m == nil || len(problems) != 0 {
				t.Fatalf("load %s: %q", dir, problems)
			}
			modules := treeModules(dir, m)
			if !slices.Equal(modules, want[id]) {
				t.Fatalf("%s's entry and services name %q, the test loads %q", id, modules, want[id])
			}
			if len(modules) == 0 {
				return
			}
			loaded := loadWithNode(t, node, dir, modules)
			t.Logf("plain node loaded %s from %s: %v", id, dir, loaded)
			if !slices.Equal(slices.Sorted(maps.Keys(loaded)), modules) {
				t.Fatalf("node loaded %q, want %q", slices.Sorted(maps.Keys(loaded)), modules)
			}
			for _, entry := range EntryFiles {
				if exports, ok := loaded[entry]; ok && len(exports) == 0 {
					t.Errorf("%s's %s exports nothing", id, entry)
				}
			}
		})
	}
}

// copyShipped copies extensions/ID's tracked files less the author's tooling (ext.AuthorTooling) from the working tree
// to dir: the release's tree (git archive, .gitattributes), with the bytes as they are now.
func copyShipped(t *testing.T, repo, id, dir string) {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "ls-files", "-z", "--", "extensions/"+id).Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	copied := 0
	for _, name := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		rel := strings.TrimPrefix(name, "extensions/"+id+"/")
		if name == "" || AuthorTooling(rel) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, data, 0o644); err != nil {
			t.Fatal(err)
		}
		copied++
	}
	if copied == 0 {
		t.Fatalf("extensions/%s has no tracked file", id)
	}
}

// treeModules: the tree's entry (EntryFiles) and each service's run and stop scripts under {{ext.dir}}, sorted, relative.
func treeModules(dir string, m *Manifest) []string {
	var modules []string
	add := func(rel string) {
		if !slices.Contains(modules, rel) {
			modules = append(modules, rel)
		}
	}
	for _, entry := range EntryFiles {
		if _, err := os.Stat(filepath.Join(dir, entry)); err == nil {
			add(entry)
		}
	}
	for _, s := range m.Services {
		for _, word := range append(slices.Clone(s.Run), s.Stop...) {
			rel, ok := strings.CutPrefix(word, "{{ext.dir}}/")
			if ok && importScript(rel) {
				add(rel)
			}
		}
	}
	slices.Sort(modules)
	return modules
}

// loadWithNode imports each module with plain Node from outside the tree's folder and answers each one's export names.
// The paths go in the environment, not argv: a service's isMain reads process.argv[1], and none may start.
func loadWithNode(t *testing.T, node, dir string, modules []string) map[string][]string {
	t.Helper()
	const script = `import { pathToFileURL } from "node:url";
const out = {};
for (const rel of JSON.parse(process.env.ABOX_TEST_MODULES)) {
  out[rel] = Object.keys(await import(pathToFileURL(process.env.ABOX_TEST_TREE + "/" + rel).href)).sort();
}
process.stdout.write(JSON.stringify(out));
process.exit(0);
`
	list, _ := json.Marshal(modules)
	cmd := exec.Command(node, "--input-type=module", "-e", script)
	cmd.Dir = filepath.Dir(dir)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "ABOX_TEST_TREE=" + dir, "ABOX_TEST_MODULES=" + string(list)}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("plain node imports %q from %s: %v\n%s", modules, dir, err, stderr.String())
	}
	loaded := map[string][]string{}
	if err := json.Unmarshal(out, &loaded); err != nil {
		t.Fatalf("node's answer %q: %v\n%s", out, err, stderr.String())
	}
	return loaded
}

// typeStrippingNode: the node on PATH if it strips types by default (22.18+; the box and the gate run 26), or a skip.
func typeStrippingNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH")
	}
	version, err := exec.Command(node, "-p", "process.versions.node").Output()
	if err != nil {
		t.Fatal(err)
	}
	var major, minor int
	if _, err := fmt.Sscanf(string(version), "%d.%d", &major, &minor); err != nil || major < 22 || major == 22 && minor < 18 {
		t.Skipf("node %s strips no types by default", strings.TrimSpace(string(version)))
	}
	return node
}
