package ext

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// One round says the unknown keys and the rules' problems together, each at the position of the key it names. The
// decode's lines name the manifest's id, as the rules' lines do, not its folder.
func TestValidationSaysEveryProblemInOneRoundEachAtItsKey(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tree")
	files := outsideHello()
	files["extension.json"] = []byte(`{"id": "hello",
  "version": "1.0",
  "name": "Hello", "descripton": "d", "requires": ["docker"], "icon": "icon.png",
  "sevrices": {"hello": {"run": ["/bin/true"]}},
  "agents": {"pth": ["/opt/abox/tools/hello/bin"]},
  "data": {"dirs": ["/etc/hello"]}}`)
	file := root + "/extension.json"
	v := ValidateOutside(FilesReader(root, files), root, nil)
	want := []string{
		"extension hello: " + file + `:3:20: descripton: unknown key. Did you mean "description"?`,
		"extension hello: " + file + `:4:3: sevrices: unknown key. Did you mean "services"?`,
		"extension hello: " + file + `:5:14: agents.pth: unknown key. Did you mean "path"?`,
		"extension hello: " + file + `:2:3: version "1.0" is not MAJOR.MINOR.PATCH`,
		"extension hello: " + file + `:1:1: description is empty`,
		"extension hello: " + file + `:6:12: data.dirs: "/etc/hello" must be below /var/lib/ or /var/backups/, or in the agents' home (~/)`,
	}
	if v.OK || !slices.Equal(v.Problems, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(v.Problems, "\n"), strings.Join(want, "\n"))
	}
}

// A problem of a key in a list or an object is at that key; one of a key not given is at its nearest given parent.
func TestAProblemIsPlacedAtTheKeyItNames(t *testing.T) {
	data := []byte("{\"id\": \"x\",\n  \"files\": [{\"source\": \"a\"},\n    {\"target\": \"~/.ssh/x\"}]}")
	got := place(data, "/d", []string{
		`extension x: files[1].target: "~/.ssh/x" is abox's own`,
		`extension x: files[1].mode is not an octal mode`,
		`extension x: name is empty`,
		`extension x: the tree has no README`,
		`/d: files/again.txt is a symbolic link`,
	})
	want := []string{
		`extension x: /d/extension.json:3:6: files[1].target: "~/.ssh/x" is abox's own`,
		`extension x: /d/extension.json:3:5: files[1].mode is not an octal mode`,
		`extension x: /d/extension.json:1:1: name is empty`,
		`extension x: the tree has no README`,
		`/d: files/again.txt is a symbolic link`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
