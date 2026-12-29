package golden

import (
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const box = `# args: help
# exit: 0
--- stdout
usage
--- calls
systemctl daemon-reload
systemctl enable a
systemctl daemon-reload
systemctl enable b
--- tree
etc d 755
etc/a f 644
--- etc/instance.json
{
  "web": {
    "enabled": true,
    "my key/x": 4.0
  },
  "users": [
    {
      "name": "a, \"b\""
    },
    "x"
  ],
  "none": []
}
--- log
one
--- log
two
`

// long makes each part of a case worth writing as a change.
func long(text string) string {
	d := parse(text)
	for i := range d.parts {
		if !strings.HasPrefix(d.parts[i].body, "{") {
			d.parts[i].body = strings.Repeat("the same line again\n", 100) + d.parts[i].body
		}
		d.parts[i].name = strings.TrimSuffix(d.parts[i].name, " (2)")
	}
	return d.text()
}

func packed(t *testing.T, text, base string) string {
	t.Helper()
	got := Pack(text, map[string]string{"x/base": base})
	first, rest, _ := strings.Cut(got, "\n")
	if first != "# as x/base" {
		t.Fatalf("not a change of the base:\n%s", got)
	}
	back, err := expand(rest, base)
	if err != nil || back != text {
		t.Fatalf("%v: expands to\n%s", err, back)
	}
	return rest
}

func TestACaseHoldsOnlyWhatItChanges(t *testing.T) {
	base := long(box)
	for _, c := range []struct{ name, old, new, want string }{
		{"nothing", "", "", "# args: help\n# exit: 0\n"},
		{"the status", "# exit: 0", "# exit: 1", "# args: help\n# exit: 1\n"},
		{"a line", "etc/a f 644\n", "etc/a f 600\netc/b f 644\n",
			"# args: help\n# exit: 0\n--- tree: changed\n-etc/a f 644\n+etc/a f 600\n+etc/b f 644\n"},
		{"a line that stands twice", "systemctl enable a\nsystemctl daemon-reload\n", "systemctl enable a\n",
			"# args: help\n# exit: 0\n--- calls: changed\n systemctl enable a\n-systemctl daemon-reload\n"},
		{"the second of two parts with one name", "two\n", "three\n", "# args: help\n# exit: 0\n--- log (2): changed\n-two\n+three\n"},
		{"a part that is gone", "--- calls\n", "--- others\n", ""},
	} {
		got := packedOrEmpty(t, strings.Replace(base, c.old, c.new, 1), base, c.want)
		if got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
}

func packedOrEmpty(t *testing.T, text, base, want string) string {
	t.Helper()
	if want == "" { // the parts would come back in another order: the case is written whole
		if got := Pack(text, map[string]string{"x/base": base}); got != text {
			t.Errorf("not whole:\n%s", got)
		}
		return ""
	}
	return packed(t, text, base)
}

func TestAChangeInJSONNamesItsPath(t *testing.T) {
	big := strings.Replace(box, `  "none": []`, `  "none": [],`+"\n"+`  "text": "`+strings.Repeat("x", 2000)+`"`, 1)
	text := strings.NewReplacer(`"enabled": true`, `"enabled": false`, `4.0`, `4`, `    "x"`+"\n", `    "x",`+"\n"+`    "y"`+"\n").Replace(big)
	want := "# args: help\n# exit: 0\n--- etc/instance.json: changed\n" +
		"-.web.enabled = true\n-.web.\"my key/x\" = 4.0\n+.web.enabled = false\n+.web.\"my key/x\" = 4\n .users[1] = \"x\"\n+.users[2] = \"y\"\n"
	if got := packed(t, text, big); got != want {
		t.Errorf("%s\nwant:\n%s", got, want)
	}
	if got := Differences(big, strings.Replace(big, "4.0", "5", 1)); got != "etc/instance.json\n  line 2\n    -.web.\"my key/x\" = 4.0\n    +.web.\"my key/x\" = 5\n" {
		t.Errorf("the difference:\n%s", got)
	}
}

func TestTextThatIsNoIndentedJSONStaysAsItIs(t *testing.T) {
	for _, body := range []string{"", "not json\n", "{}\n", `{"a": 1}` + "\n", "{\n    \"a\": 1\n}\n", "{\n  \"a\": 1\n}", "{\n  \"a\": 1,\n  \"a\": 2\n}\n", "{\n  \"a\": {\n  }\n}\n"} {
		if got := flat(body); got != nil {
			t.Errorf("%q: %q", body, got)
		}
	}
}

func TestEveryChangeIsFoundAgain(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	text := func() []string {
		out := make([]string, r.Intn(12))
		for i := range out {
			out[i] = string(rune('a' + r.Intn(3))) // few letters: most lines stand more than once
		}
		return out
	}
	for range 20000 {
		before, after := text(), text()
		script := diff(before, after)
		if got, err := patch(before, script); err != nil || !slices.Equal(got, after) {
			t.Fatalf("%q -> %q by %q: %q %v", before, after, script, got, err)
		}
	}
}

func TestAChangeThatDoesNotFitItsBaseIsAnError(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"base": box, "gone": "# as nothing\n", "line": "# as base\n--- tree: changed\n-etc/z f 644\n",
		"part": "# as base\n--- other: changed\n-x\n", "empty": "# as base\n--- tree: changed\n\n"} {
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{"gone": "nothing.txt", "line": `no line for "-etc/z f 644"`, "part": `no part "other"`, "empty": "an empty line"} {
		if _, err := Read(dir, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDifferencesNamesThePartAndTheLine(t *testing.T) {
	got := Differences(box, strings.NewReplacer("# exit: 0", "# exit: 1", "etc/a f 644\n", "etc/a f 600\n", "--- log\ntwo\n", "--- more\nnew\n").Replace(box))
	want := "head\n  line 2\n    -# exit: 0\n    +# exit: 1\ntree\n  line 2\n    -etc/a f 644\n    +etc/a f 600\nlog (2): not there\nmore: not recorded\n  line 1\n    +new\n"
	if got != want {
		t.Errorf("%s\nwant:\n%s", got, want)
	}
	if got := Differences("--- a\n--- b\n", "--- b\n--- a\n"); got == "" {
		t.Error("another order of the parts is no difference")
	}
	if got := Differences("--- a\nx", "--- a\nx\n"); got == "" {
		t.Error("a missing last line end is no difference")
	}
}

func TestEveryRecordingReads(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "golden")
	changes := 0
	for _, group := range []string{"box-apply", "diag", "harness", "install", "life", "upgrade"} {
		dir := filepath.Join(root, group)
		files, err := filepath.Glob(filepath.Join(dir, "*", "*.txt"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v %v", group, files, err)
		}
		for _, f := range files {
			rel, _ := filepath.Rel(dir, strings.TrimSuffix(f, ".txt"))
			if _, err := Read(dir, filepath.ToSlash(rel)); err != nil {
				t.Errorf("%s: %v", group, err)
			}
			if data, err := os.ReadFile(f); err == nil && strings.HasPrefix(string(data), asBase) {
				changes++
			}
		}
	}
	if changes == 0 {
		t.Error("no recording is a change of another one")
	}
}
