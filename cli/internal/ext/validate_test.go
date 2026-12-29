package ext

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Validate checks one of abox's own extensions alone, as a box's catalog would (the tests' oracle): manifest, skills,
// single-extension catalog checks and digest. Requirements are notes.
func Validate(r Reader, dir string) *Validation {
	dir = filepath.Clean(dir)
	v := &Validation{Problems: []string{}, Notes: []string{}}
	m, problems, found := loadOne(r, dir, filepath.Base(dir), OriginAbox, true)
	if !found {
		v.Problems = append(v.Problems, fmt.Sprintf("%s: no %s (an extension's folder holds its manifest)", dir, ManifestFile))
	}
	v.Problems = append(v.Problems, problems...)
	if m != nil {
		v.ID, v.Version = m.ID, m.Version
		if problems == nil {
			alone := Catalog{m.ID: m}
			v.Problems = append(append(v.Problems, alone.checkAgentsEnv()...), alone.checkDeclared()...)
			text, notes := m.reviewTree(r, nil)
			v.Problems, v.Notes = append(v.Problems, text...), append(v.Notes, notes...)
		}
		for _, id := range m.Requires {
			v.Notes = append(v.Notes, fmt.Sprintf("requires %s: checked when it is added", id))
		}
	}
	if found {
		if digest, err := TreeDigest(r, dir); err != nil {
			v.Problems = append(v.Problems, err.Error())
		} else {
			v.Digest = digest
		}
	}
	v.OK = len(v.Problems) == 0
	return v
}

// Every extension of the tree passes Validate (a folder of the tree's extensions/ is one).
func TestTheTreesExtensionsValidate(t *testing.T) {
	root := "../../../extensions"
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		t.Fatalf("the tree's extensions: %d, %v", len(entries), err)
	}
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() {
			continue
		}
		v := Validate(osReader(), filepath.Join(root, id))
		if !v.OK {
			t.Errorf("%s: %q", id, v.Problems)
		}
		for _, n := range v.Notes {
			if !strings.HasPrefix(n, "requires ") {
				t.Errorf("%s: a note: %s", id, n)
			}
		}
	}
}

// The one privilege model: each first-party tree passes ext validate as an outside extension, hooks and skills
// included. The exception: a harness's tree from outside is refused (only that problem).
func TestTheFirstPartyExtensionsAreValidOutsideExtensions(t *testing.T) {
	const root = "../../../extensions"
	ids := []string{"claude-code", "docker", "github", "hindsight", "mise", "opencode"}
	for _, id := range ids {
		v := ValidateOutside(osReader(), filepath.Join(root, id), nil)
		if id == "claude-code" || id == "opencode" {
			if v.OK || len(v.Problems) == 0 || !strings.Contains(strings.Join(v.Problems, "\n"), "provides.agent-harness@1: only a trusted extension") {
				t.Errorf("%s from outside: %q", id, v.Problems)
			}
			continue
		}
		if !v.OK || v.ID != id {
			t.Errorf("%s: %q", id, v.Problems)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var trees []string
	for _, e := range entries {
		if e.IsDir() {
			trees = append(trees, e.Name())
		}
	}
	if !slices.Equal(trees, ids) {
		t.Errorf("the first-party trees are %q, the test validates %q", trees, ids)
	}
}

// ext validate DIR checks one folder alone; requires are notes.
func TestValidateAFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ext-test")
	copyTree(t, "testdata/ext-test", dir)
	digest, err := TreeDigest(osReader(), dir)
	if err != nil {
		t.Fatal(err)
	}
	v := Validate(osReader(), dir)
	if !v.OK || v.ID != "ext-test" || v.Version != "1.0.0" || v.Digest != digest || len(v.Problems) != 0 || len(v.Notes) != 0 {
		t.Errorf("a valid folder: %+v", v)
	}

	dep := filepath.Join(t.TempDir(), "ext-dep")
	copyTree(t, "testdata/ext-dep", dep)
	v = Validate(osReader(), dep)
	if !v.OK || v.ID != "ext-dep" || !slices.Equal(v.Notes, []string{"requires ext-test: checked when it is added"}) {
		t.Errorf("a folder that requires another: %+v", v)
	}
}

func TestValidateSaysEveryProblem(t *testing.T) {
	cases := []struct {
		name   string
		folder string
		change func(t *testing.T, dir string)
		want   []string // each in a problem line
		id     string
	}{
		{"the manifest's own problems", "ext-test", func(t *testing.T, dir string) {
			editManifest(t, dir, func(m map[string]any) {
				m["version"] = "1"
				m["name"] = " "
			})
		}, []string{`/extension.json:1:1692: version "1" is not MAJOR.MINOR.PATCH`, "/extension.json:1:782: name is empty"}, "ext-test"},
		{"a guard rail", "ext-test", func(t *testing.T, dir string) {
			editManifest(t, dir, func(m map[string]any) {
				m["files"].([]any)[0].(map[string]any)["target"] = "/usr/local/bin/x"
			})
		}, []string{`"/usr/local/bin/x" is not under /etc/abox/ext/ext-test/`}, "ext-test"},
		{"a folder not named after the id", "other", nil, []string{`id "ext-test" differs from its folder "other"`}, "ext-test"},
		{"a manifest that does not parse", "ext-test", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ManifestFile), `{"id": "ext-test", "id": "ext-test"}`)
		}, []string{"extension ext-test: ", "extension.json"}, ""},
		{"no manifest", "ext-test", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, ManifestFile)); err != nil {
				t.Fatal(err)
			}
		}, []string{"no extension.json"}, ""},
		{"a link in the folder", "ext-test", func(t *testing.T, dir string) {
			if err := os.Symlink("conf.tmpl", filepath.Join(dir, "files", "elsewhere")); err != nil {
				t.Fatal(err)
			}
		}, []string{"files/elsewhere is not a regular file"}, "ext-test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), c.folder)
			copyTree(t, "testdata/ext-test", dir)
			if c.change != nil {
				c.change(t, dir)
			}
			v := Validate(osReader(), dir)
			if v.OK || v.ID != c.id || len(v.Problems) == 0 {
				t.Fatalf("%+v", v)
			}
			all := strings.Join(v.Problems, "\n")
			for _, w := range c.want {
				if !strings.Contains(all, w) {
					t.Errorf("no problem says %q:\n%s", w, all)
				}
			}
		})
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestValidateOutsideChecksATreeAlone(t *testing.T) {
	root := filepath.Join(t.TempDir(), "any-name")
	v := ValidateOutside(FilesReader(root, outsideHello()), root, []string{"docker"})
	if !v.OK || v.ID != "hello" || v.Version != "1.0.0" || v.Digest != "" || len(v.Problems) != 0 || len(v.Notes) != 0 {
		t.Errorf("a valid tree: %+v", v)
	}

	files := outsideHello()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"Hello"`, `"Hello", "requires": ["docker"]`, 1))
	files["data/backup"] = []byte{0xff}
	v = ValidateOutside(FilesReader(root, files), root, nil)
	// one round: the hook's check runs beside the text check, so a second round finds nothing new
	if v.OK || v.ID != "hello" || !slices.Equal(v.Problems, []string{"extension hello: data/backup is not text (UTF-8 with no NUL)",
		"extension hello: data/backup: a hook is NAME.ts, NAME.mjs or NAME.js (run by the box's Node) or a script with a #! line"}) ||
		!slices.Equal(v.Notes, []string{"requires docker: checked when it is added", ownNote}) {
		t.Errorf("a broken tree, abox's own ids not known: %+v", v)
	}

	v = ValidateOutside(FilesReader(root, map[string][]byte{"README": nil}), root, nil)
	if v.OK || v.ID != "" || len(v.Problems) != 1 || !strings.Contains(v.Problems[0], "no extension.json") {
		t.Errorf("no manifest: %+v", v)
	}
}
