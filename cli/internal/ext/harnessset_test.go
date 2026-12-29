package ext

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Security: the box layer's harness set (box.HarnessIDs and the profile readers) is the validated trusted catalog's: a
// manifest failing validation gives it nothing, whichever release folder it is read from.
func TestTheBoxsHarnessSetIsTheValidatedCatalogs(t *testing.T) {
	stub, err := os.ReadFile(filepath.Join("testdata", "stubharness", "stubharness", "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stubharness/extension.json", string(stub))
	write("stubharness/icon.png", string(PlaceholderIcon()))
	write("stubharness/bin/stub-auth", "#!/bin/sh\n")
	write("stubharness/src/server.ts", "")
	write("stubharness/skeletons/note.md", "title: {{name}}\n")
	bad := strings.ReplaceAll(strings.ReplaceAll(string(stub), `"stubharness"`, `"badharness"`), `".stubharness/skills"`, `"../x"`)
	write("badharness/extension.json", bad)
	write("badharness/icon.png", string(PlaceholderIcon()))
	write("badharness/bin/stub-auth", "#!/bin/sh\n")
	write("badharness/skeletons/note.md", "title: {{name}}\n")
	write("install.json", `{"harness":{"choices":["stubharness"],"default":"stubharness"}}`)
	s := HarnessSetIn(sys.OSFS{NoSync: true}, dir)
	if !slices.Equal(s.IDs, []string{"stubharness"}) || s.Default != "stubharness" {
		t.Fatalf("the set: %+v", s)
	}
	if s.SkillsLink["stubharness"] != ".stubharness/skills" || s.Subscription["stubharness"] != "stubco" ||
		!slices.Equal(s.EnvPrefixes["stubharness"], []string{"STUBH_"}) {
		t.Fatalf("the stub's profile: %+v", s)
	}
	if a := aliasesIn(t, dir); a["stubh"] != "stubharness" {
		t.Fatalf("the stub's alias: %+v", a)
	}
	if _, ok := s.SkillsLink["badharness"]; ok {
		t.Fatalf("an invalid manifest reached the set: %+v", s)
	}
	rel := HarnessSetIn(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"))
	if !slices.Equal(rel.IDs, []string{"claude-code", "opencode"}) || rel.Default != "opencode" || rel.Subscription["claude-code"] != "anthropic" {
		t.Fatalf("the release's set: %+v", rel)
	}
}

// The client's harness table (box's release-harnesses.json) is generated from the release's validated trusted manifests
// : the aliases, ids, admin trees, subscriptions, session prefs and env_prefixes, and the name the session verb's help
// says: the session TUI's name (session.tui.name), else the manifest's. A manifest change that forgets the table fails
// here; cd cli && ABOX_GOLDEN_UPDATE=1 go test ./internal/ext -run ReleaseHarnessTable rewrites it.
func TestTheReleaseHarnessTableIsTheManifests(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "extensions")
	cat, _ := Load(sys.OSFS{NoSync: true}, dir, OriginAbox)
	file := filepath.Join("..", "box", "release-harnesses.json")
	onDisk, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := box.ReleaseTable{Harnesses: map[string]box.ReleaseHarness{}, EnvPrefixes: []string{}}
	for _, id := range cat.Harnesses() {
		p := cat[id].HarnessProfile()
		if p == nil {
			continue
		}
		want.EnvPrefixes = append(want.EnvPrefixes, p.EnvPrefixes...)
		if p.Alias == "" {
			continue
		}
		name := cat[id].Name
		if p.Session != nil && p.Session.TUI != nil && p.Session.TUI.Name != "" {
			name = p.Session.TUI.Name
		}
		want.Harnesses[p.Alias] = box.ReleaseHarness{ID: id, Name: name, Admin: p.Admin != nil, Subscription: p.Subscription != nil, Prefs: releasePrefsOf(p)}
	}
	slices.Sort(want.EnvPrefixes)
	want.EnvPrefixes = slices.Compact(want.EnvPrefixes)
	data := releaseTableFile(t, want)
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if string(data) != string(onDisk) {
		t.Fatalf("box/release-harnesses.json drifted from extensions/*/extension.json. Rewrite it with cd cli && ABOX_GOLDEN_UPDATE=1 go test ./internal/ext -run ReleaseHarnessTable\n got %s\nwant %s", onDisk, data)
	}
	if rel := aliasesIn(t, dir); rel["claude"] != "claude-code" || !maps.Equal(rel, box.ReleaseAliases) ||
		!want.Harnesses["opencode"].Admin || !want.Harnesses["claude"].Subscription || len(want.Harnesses["opencode"].Prefs) != 1 ||
		want.Harnesses["claude"].Name == "" || !reflect.DeepEqual(want.Harnesses, box.ReleaseHarnesses) {
		t.Fatalf("the release's table: %+v (aliases %v)", want, box.ReleaseAliases)
	}
}

// releaseTableFile: the table as the file holds it, a line per harness and one for the prefixes (the boundary test
// counts lines).
func releaseTableFile(t *testing.T, table box.ReleaseTable) []byte {
	t.Helper()
	line := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var rows []string
	for _, alias := range slices.Sorted(maps.Keys(table.Harnesses)) {
		rows = append(rows, "    "+line(alias)+": "+line(table.Harnesses[alias]))
	}
	return []byte("{\n  \"harnesses\": {\n" + strings.Join(rows, ",\n") + "\n  },\n  \"env_prefixes\": " + line(table.EnvPrefixes) + "\n}\n")
}

// The box's harness set carries each harness's session prefs from its manifest (session.prefs on the box writes the
// files the installed manifests declare, not the binary's table).
func TestTheHarnessSetCarriesTheManifestsSessionPrefs(t *testing.T) {
	set := HarnessSetIn(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"))
	got := set.Prefs["opencode"]
	if len(got) != 1 || got[0] != (box.ReleasePref{Path: ".config/opencode/tui.json", Max: 16 << 10, JSON: true}) || len(set.Prefs["claude-code"]) != 0 {
		t.Fatalf("prefs: %+v", set.Prefs)
	}
}

// aliasesIn: dir's validated trusted harnesses' aliases, alias to id.
func aliasesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	cat, _ := Load(sys.OSFS{NoSync: true}, dir, OriginAbox)
	out := map[string]string{}
	for _, id := range cat.Harnesses() {
		if p := cat[id].HarnessProfile(); p != nil && p.Alias != "" {
			out[p.Alias] = id
		}
	}
	return out
}
