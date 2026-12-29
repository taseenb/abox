package extcmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
)

func initRun(t *testing.T, parent string, args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, append([]string{"ext", "init"}, args...)...)
	return code, strings.ReplaceAll(h.Out.String(), parent, "<DIR>"), strings.ReplaceAll(h.Err.String(), parent, "<DIR>")
}

// ext init without a flag writes the one-file extension: the manifest and main.ts, nothing else.
func TestInitWritesTheSmallestExtension(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "hello")
	code, out, errOut := initRun(t, parent, dir)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	clitest.Golden(t, "init.txt", out)
	tree := treeOf(t, dir)
	if got, want := slices.Sorted(maps.Keys(tree)), []string{"extension.json", "icon.png", "main.ts"}; !slices.Equal(got, want) {
		t.Fatalf("files %q, want %q", got, want)
	}
	var m map[string]any
	if err := json.Unmarshal(tree["extension.json"], &m); err != nil {
		t.Fatal(err)
	}
	// Init writes the manifest's format (not an abox range: the author adds one when they need it)
	if got := slices.Sorted(maps.Keys(m)); !slices.Equal(got, []string{"description", "format", "icon", "id", "name", "ops", "version"}) || m["format"] != 1.0 {
		t.Errorf("the manifest's keys: %q", got)
	}
	if code, out, _ := validateRun(t, parent, dir); code != 0 || !strings.HasPrefix(out, "ok hello 0.1.0 sha256:") {
		t.Fatalf("ext validate: exit %d, %q", code, out)
	}
	code, out, _ = initRun(t, parent, "--json", filepath.Join(parent, "other"), "--id", "my-tool")
	if code != 0 {
		t.Fatalf("--json --id: exit %d", code)
	}
	clitest.Golden(t, "init.json", out)
	if code, out, _ := validateRun(t, parent, filepath.Join(parent, "other")); code != 0 || !strings.HasPrefix(out, "ok my-tool 0.1.0") {
		t.Fatalf("ext validate of --id my-tool in other/: exit %d, %q", code, out)
	}
}

func TestInitsFlagsCombineAndValidate(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	n := 0
	for _, provides := range append([]string{""}, ext.InitContracts()...) {
		for bits := range 32 {
			var args []string
			for i, flag := range []string{"--service", "--compose", "--page", "--skill", "--typecheck"} {
				if bits&(1<<i) != 0 {
					args = append(args, flag)
				}
			}
			if provides != "" {
				args = append(args, "--provides", provides)
			}
			n++
			dir := filepath.Join(parent, fmt.Sprintf("x%d", n))
			code, _, errOut := initRun(t, parent, append([]string{dir}, args...)...)
			if provides != "" && bits&2 != 0 {
				if _, err := os.Stat(dir); code != 2 || !strings.Contains(errOut, "--compose") || err == nil {
					t.Errorf("%q: exit %d, %q, %v", args, code, errOut, err)
				}
				continue
			}
			if code != 0 || errOut != "" {
				t.Errorf("%q: exit %d, %q", args, code, errOut)
				continue
			}
			if code, out, _ := validateRun(t, parent, dir); code != 0 || !strings.HasPrefix(out, fmt.Sprintf("ok x%d 0.1.0 sha256:", n)) {
				t.Errorf("%q: ext validate: exit %d, %q", args, code, out)
			}
		}
	}
}

func TestInitTakesAnEmptyFolderAndRefusesAFullOne(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	empty := filepath.Join(parent, "empty-one")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := initRun(t, parent, empty); code != 0 {
		t.Fatalf("an empty folder: exit %d, %q", code, errOut)
	}
	if info, _ := os.Stat(empty); info.Mode().Perm() != 0o700 {
		t.Errorf("the folder's own mode changed: %v", info.Mode())
	}
	before, _ := os.ReadFile(filepath.Join(empty, "extension.json"))
	code, out, errOut := initRun(t, parent, empty)
	if code != 1 || out != "" || errOut != "abox: ext init: <DIR>/empty-one is not empty. Give a new or empty folder\n" {
		t.Fatalf("a full folder: exit %d, %q, %q", code, out, errOut)
	}
	if after, _ := os.ReadFile(filepath.Join(empty, "extension.json")); string(after) != string(before) {
		t.Error("the refused init changed the folder")
	}
	file := filepath.Join(parent, "a-file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := initRun(t, parent, file); code != 1 || !strings.Contains(errOut, "exists and is not a folder") {
		t.Fatalf("a file: exit %d, %q", code, errOut)
	}
}

func TestInitRefusesABadID(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	for _, args := range [][]string{{filepath.Join(parent, "Hello")}, {"--id", "a_b", filepath.Join(parent, "x")}, {}} {
		code, _, errOut := initRun(t, parent, args...)
		if code != 2 || !strings.Contains(errOut, "ext init") {
			t.Errorf("%q: exit %d, %q", args, code, errOut)
		}
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Errorf("a refused init wrote %v", entries)
	}
}

// initVariants: ext init's variants, one per flag, each recorded in testdata/golden/init-NAME/.
var initVariants = []struct {
	name string
	args []string
}{
	{"plain", nil},
	{"service", []string{"--service"}},
	{"compose", []string{"--compose"}},
	{"page", []string{"--page"}},
	{"skill", []string{"--skill"}},
	{"typecheck", []string{"--typecheck"}},
	{"service-typecheck", []string{"--service", "--typecheck"}},
	{"provides-trigger-1", []string{"--provides", "trigger@1"}},
	{"provides-repo-host-1", []string{"--provides", "repo-host@1"}},
}

// The variants' trees are recorded, and each validates. runner/test/init-templates.test.ts runs each one's tests
// with the box's Node, so a template change fails here until re-recorded: `cd cli && ABOX_GOLDEN_UPDATE=1 go test
// ./internal/cmds/extcmd/ -run InitVariants`. Files under contracts/ are compared with the registry, icon.png and
// test/run.ts with their templates, and never recorded (one copy). extension.schema.json is left out (the binary's own, ext.Schema). Every typed variant (--typecheck,
// --provides) records the end of its abox-ext.d.ts, below the types that every extension has: the runner typechecks each on its own, as its author does (npm run check).
func TestInitVariantsAreRecordedAndValidate(t *testing.T) {
	t.Parallel()
	update := os.Getenv("ABOX_GOLDEN_UPDATE") == "1" || clitest.Updating()
	for _, v := range initVariants {
		t.Run(v.name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "hello")
			code, out, errOut := initRun(t, parent, append([]string{dir}, v.args...)...)
			if code != 0 || errOut != "" {
				t.Fatalf("exit %d, stderr %q", code, errOut)
			}
			if code, out, _ := validateRun(t, parent, dir); code != 0 || !strings.HasPrefix(out, "ok hello 0.1.0 sha256:") {
				t.Fatalf("ext validate: exit %d, %q", code, out)
			}
			provides := strings.HasPrefix(v.name, "provides-")
			if tests := strings.Contains(out, "`npm test` in <DIR>/hello"); tests != provides {
				t.Errorf("the output says how to run its tests: %v, want %v:\n%s", tests, provides, out)
			}
			got := treeOf(t, dir)
			// the type-checking files: the schema and the entry's types are the binary's own, never recorded
			typed := strings.HasSuffix(v.name, "typecheck") || provides
			if _, ok := got[ext.SchemaFile]; ok != typed || ok && !bytes.Equal(got[ext.SchemaFile], ext.Schema(buildinfo.Version)) {
				t.Errorf("%s: written %v, want %v as ext.Schema(%s)", ext.SchemaFile, ok, typed, buildinfo.Version)
			}
			// the entry's types are its manifest's (ext types --for DIR), recorded in every typed variant, which
			// runner/test/init-templates.test.ts typechecks as their authors do (npm run check)
			if _, ok := got[ext.EntryTypesFile]; ok != typed {
				t.Errorf("%s: written %v, want %v", ext.EntryTypesFile, ok, typed)
			} else if ok {
				if code, types, errOut := typesRun(t, "--for", dir); code != 0 || !bytes.Equal(got[ext.EntryTypesFile], []byte(types)) {
					t.Errorf("%s is not ext types --for DIR's (exit %d, %q)", ext.EntryTypesFile, code, errOut)
				}
			}
			delete(got, ext.SchemaFile)
			for rel, data := range got {
				if strings.HasPrefix(rel, "contracts/") {
					if registry, err := os.ReadFile(filepath.Join(registryRoot, filepath.FromSlash(rel))); err != nil || !bytes.Equal(data, registry) {
						t.Errorf("%s is not the registry's (%v)", rel, err)
					}
					delete(got, rel)
				}
			}
			for rel, source := range map[string]string{"icon.png": "icon.png", "test/run.ts": "tests/tree/test/run.ts"} {
				data, ok := got[rel]
				if ok != (rel == "icon.png" || provides) || ok && !bytes.Equal(data, authoring(t, source)) {
					t.Errorf("%s: written %v, or not the template's", rel, ok)
				}
				delete(got, rel)
			}
			if data, ok := got[ext.EntryTypesFile]; ok {
				own, found := bytes.CutPrefix(data, slices.Concat(authoring(t, "types/abox-ext.d.ts"), []byte("\n"), authoring(t, "types/abox-kit.d.ts")))
				if !found {
					t.Errorf("%s does not begin with the types that every extension has", ext.EntryTypesFile)
				}
				got[ext.EntryTypesFile] = own
			}
			golden := filepath.Join("testdata", "golden", "init-"+v.name)
			if update {
				if err := os.RemoveAll(golden); err != nil {
					t.Fatal(err)
				}
				for rel, data := range got {
					path := filepath.Join(golden, filepath.FromSlash(rel))
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, data, 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			want := filesOf(t, golden) // the checkout's modes are its clone's (umask 0002: 0664), not ext init's
			clitest.Seen(t, golden)
			for _, rel := range keysOf(got, want) {
				switch g, w := got[rel], want[rel]; {
				case w == nil:
					t.Errorf("%s: ext init writes it, %s has none (ABOX_GOLDEN_UPDATE=1 records it)", rel, golden)
				case g == nil:
					t.Errorf("%s: %s has it, ext init does not write it (ABOX_GOLDEN_UPDATE=1 records it)", rel, golden)
				case !bytes.Equal(g, w):
					t.Errorf("%s differs from %s's (ABOX_GOLDEN_UPDATE=1 records it):\n--- got ---\n%s", rel, golden, g)
				}
			}
		})
	}
}

// ext init's files are 0644 whatever the umask or the folder's group bits (its templates are embedded, so no tree's
// modes reach them): under umask 0, in a group-writable parent, a typed variant's files are still 0644.
func TestInitWritesItsModesWhateverTheUmask(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o775); err != nil {
		t.Fatal(err)
	}
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	dir := filepath.Join(parent, "hello")
	if code, _, errOut := initRun(t, parent, dir, "--provides", "trigger@1"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if tree := treeOf(t, dir); len(tree) < 3 {
		t.Fatalf("files %q", slices.Sorted(maps.Keys(tree)))
	}
}

const registryRoot = "../../../.."

// authoring is a file that ext init copies, as the repository has it.
func authoring(t *testing.T, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "ext", "authoring", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// treeOf: every file under dir by slash path; each is 0644 (ext init writes no executable).
func treeOf(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	return readTree(t, dir, true)
}

// filesOf: treeOf with no mode check, for a tree ext init did not write (a golden in the checkout).
func filesOf(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	return readTree(t, dir, false)
}

func readTree(t *testing.T, dir string, modes bool) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if modes && info.Mode().Perm() != 0o644 {
			t.Errorf("%s: mode %v", rel, info.Mode())
		}
		data, err := os.ReadFile(path)
		out[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 records the goldens)", err)
	}
	return out
}

func keysOf(trees ...map[string][]byte) []string {
	var out []string
	for _, tree := range trees {
		for k := range tree {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// --provides takes a contract with a template, once; a refusal writes nothing, and there is no --uses.
func TestInitRefusesAContractWithoutATemplate(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "hello")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--provides", "memory@1"}, "abox: ext init: --provides memory@1 has no template. --provides takes " +
			"repo-host@1 or trigger@1"},
		{[]string{"--provides", "acme/search@1"}, `abox: ext init: --provides: contract name "acme/search@1": "acme/search" is ` +
			"not lowercase letters and digits in words joined by single dashes (a letter first, 32 at most)"},
		{[]string{"--provides", "memory"}, `abox: ext init: --provides: contract name "memory" is not NAME@MAJOR, with MAJOR from 1 to 999`},
		{[]string{"--provides", "trigger@1", "--provides", "trigger@1"}, "abox: ext init takes --provides once, not 2 times"},
		{[]string{"--uses", "memory@1"}, "abox: unknown option: --uses"},
	} {
		code, out, errOut := initRun(t, parent, append([]string{dir}, c.args...)...)
		if first, _, _ := strings.Cut(errOut, "\n"); code != 2 || out != "" || first != c.want {
			t.Errorf("%q: exit %d, %q, %q", c.args, code, out, errOut)
		}
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Errorf("a refused init wrote %v", entries)
	}
}
