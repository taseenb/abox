package ext

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// entryManifest: a folder's manifest declaring an op, a service, a check and data hooks with no command.
const entryManifest = `{"id": "entry-case", "version": "1.0.0", "name": "Case", "description": "A case.", "icon": "icon.png",
  "options": {"greeting": {"type": "string", "default": "hello", "description": "A greeting."}},
  "ops": {"hello": {"summary": "Say hello"}},
  "services": {"entry-case": {}},
  "checks": [{"name": "alive", "timeout": 5}],
  "data": {"dirs": ["/var/lib/entry-case"], "backup": true, "restore": true}}`

func loadEntry(t *testing.T, files map[string][]byte) (*Manifest, []string) {
	t.Helper()
	files["icon.png"] = PlaceholderIcon()
	return LoadOutside(FilesReader("/x/entry-case", files), "/x/entry-case", nil)
}

// main.ts at the root is the entry; a commandless declaration needs it; two entries are refused.
func TestTheEntryIsFoundByName(t *testing.T) {
	m, problems := loadEntry(t, map[string][]byte{ManifestFile: []byte(entryManifest), "main.ts": []byte("export const ops = {};\n")})
	if problems != nil || m.Entry != "main.ts" {
		t.Fatalf("an entry: %q, problems %q", m.Entry, problems)
	}
	m, problems = loadEntry(t, map[string][]byte{ManifestFile: []byte(entryManifest), "main.js": []byte("export const ops = {};\n")})
	if problems != nil || m.Entry != "main.js" {
		t.Fatalf("main.js: %q, problems %q", m.Entry, problems)
	}
	_, problems = loadEntry(t, map[string][]byte{ManifestFile: []byte(entryManifest)})
	got := strings.Join(problems, "\n")
	for _, want := range []string{"ops.hello has no run and the folder has no main.ts", "services.entry-case has no run",
		"checks[0] has no command", "data.backup has no file", "data.restore has no file"} {
		if !strings.Contains(got, want) {
			t.Errorf("no entry: want %q in\n%s", want, got)
		}
	}
	_, problems = loadEntry(t, map[string][]byte{ManifestFile: []byte(entryManifest), "main.ts": nil, "main.js": nil})
	if got := strings.Join(problems, "\n"); !strings.Contains(got, "main.ts and main.js are both in the folder's root") {
		t.Errorf("two entries: %s", got)
	}
	if got := m.EntryExports(); !slices.Equal(got[KindOp], []string{"hello"}) || !slices.Equal(got[KindCheck], []string{"alive"}) ||
		!slices.Equal(got[KindService], []string{"entry-case"}) || len(got[HookBackup]) != 1 || len(got[HookRestore]) != 1 {
		t.Errorf("exports: %v", got)
	}
}

func TestAChecksNameIsOneOfItsOwn(t *testing.T) {
	for checks, want := range map[string]string{
		`[{"name": "a", "command": ["/usr/bin/x"]}]`: "checks[0]: give command or name, not both",
		`[{"timeout": 5}]`:                           "checks[0]: give command, or name",
		`[{"name": "Bad"}]`:                          `checks[0].name "Bad" is not a check's name`,
		`[{"name": "a"}, {"name": "a"}]`:             "checks[1].name: a is given twice",
	} {
		data := strings.Replace(entryManifest, `[{"name": "alive", "timeout": 5}]`, checks, 1)
		_, problems := loadEntry(t, map[string][]byte{ManifestFile: []byte(data), "main.ts": nil})
		if got := strings.Join(problems, "\n"); !strings.Contains(got, want) {
			t.Errorf("%s: want %q in\n%s", checks, want, got)
		}
	}
}

// A commandless declaration runs the runner on the export; the unit is otherwise a command's.
func TestAnImpliedCommandIsTheRunnersCall(t *testing.T) {
	m, err := Parse([]byte(strings.ReplaceAll(entryManifest, "entry-case", "case")), "case")
	if err != nil {
		t.Fatal(err)
	}
	p := boxPaths(t, "")
	m.Origin, m.Dir, m.Entry = OriginOutside, box.OutsideCatalog(p)+"/case/"+OutsideTree, "main.ts"
	if problems := m.Check(m.ID, func(string) bool { return true }); problems != nil {
		t.Fatal(problems)
	}
	s := SandboxOf(p, m, SandboxHost{})
	in := RenderInput{Values: Values{Options: map[string]any{"greeting": "hi"}}, Tree: p.Tree, Credstore: p.Credstore, Sandbox: &s}
	node, runner, entry := NodeBin(in.Tree), RunnerScript(in.Tree), filepath.Join(m.Dir, "main.ts")
	argv, err := m.OpArgv("hello", in)
	if err != nil || !slices.Equal(argv, []string{node, runner, "op", "hello", entry}) {
		t.Errorf("the op's argv: %q, %v", argv, err)
	}
	argv, err = m.CheckArgv(0, in)
	if err != nil || !slices.Equal(argv, []string{node, runner, "check", "alive", entry}) {
		t.Errorf("the check's argv: %q, %v", argv, err)
	}
	if got := m.HookCommand(in.Tree, HookBackup, "/dump"); !slices.Equal(got, []string{node, runner, "backup", "backup", entry, "/dump"}) {
		t.Errorf("the backup hook: %q", got)
	}
	units, err := RenderUnits(m, "case", in)
	if err != nil {
		t.Fatal(err)
	}
	want := "\nExecStart=" + node + ` "` + runner + `" "service" "case" "` + entry + `"` + "\n"
	if text := units["abox-case.service"]; !strings.Contains(text, want) {
		t.Errorf("the service's unit has no %q:\n%s", want, text)
	}
	// its options, as a hook and a check get them: the runner's ctx.options
	if want := "\n" + `Environment="ABOX_EXT_OPTIONS={\"greeting\":\"hi\"}"` + "\n"; !strings.Contains(units["abox-case.service"], want) {
		t.Errorf("the service's unit has no %q:\n%s", want, units["abox-case.service"])
	}
	if got := filepath.Base(RunnerScript("/opt/abox/current")); got != "extmain.ts" {
		t.Errorf("the runner: %s", got)
	}
}

// A file's content sits in the manifest, rendered as a source; one of content, source and url.
func TestAFilesContentIsInTheManifest(t *testing.T) {
	files := `"files": [{"content": "say {{options.greeting}}\n", "target": "/etc/abox/ext/entry-case/a.conf", "mode": "0644", "render": true},
    {"content": {"b": 1, "a": [true]}, "target": "/etc/abox/ext/entry-case/b.json", "mode": "0644"}],`
	data := strings.Replace(entryManifest, `"ops":`, files+` "ops":`, 1)
	m, problems := loadEntry(t, map[string][]byte{ManifestFile: []byte(data), "main.ts": nil})
	if problems != nil {
		t.Fatal(problems)
	}
	text, err := m.FileData(m.Files[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Fill(string(text), Values{Options: map[string]any{"greeting": "hi"}}); err != nil || got != "say hi\n" {
		t.Errorf("rendered content: %q, %v", got, err)
	}
	if got, _ := m.FileData(m.Files[1], nil); string(got) != "{\n  \"b\": 1,\n  \"a\": [\n    true\n  ]\n}\n" {
		t.Errorf("JSON content: %q", got)
	}
	both := strings.Replace(data, `{"content": "say`, `{"source": "a.conf", "content": "say`, 1)
	_, problems = loadEntry(t, map[string][]byte{ManifestFile: []byte(both), "main.ts": nil, "a.conf": nil})
	if got := strings.Join(problems, "\n"); !strings.Contains(got, "files[0]: give one of content, source and url") {
		t.Errorf("content and source: %s", got)
	}
}
