package ext

import (
	"encoding/json"

	"github.com/taseenb/abox/cli/internal/box"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// The stub third harness, a fixture no core file names (testdata/stubharness; payload
// runner/test/fixtures/stubharness/server.ts). Origin abox, as a release harness. Its service is not named after its
// id, so a unit name guessed from the id is wrong: only its manifest names it.
func stubHarness(t testing.TB) *Manifest {
	t.Helper()
	dir := filepath.Join("testdata", "stubharness", "stubharness")
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(data, dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Origin = OriginAbox
	return m
}

func TestStubHarness(t *testing.T) {
	m := stubHarness(t)
	// a harness is a trusted agent-harness@1 provider whatever its id; from another origin it is refused
	cat, problems := Load(sys.OSFS{NoSync: true}, filepath.Join("testdata", "stubharness"), OriginAbox)
	if problems != nil || !IsHarness(cat["stubharness"]) || strings.Join(cat.Harnesses(), ",") != "stubharness" {
		t.Errorf("the release's stub: problems %q, harnesses %v", problems, cat.Harnesses())
	}
	if _, problems := Load(sys.OSFS{NoSync: true}, filepath.Join("testdata", "stubharness"), OriginOutside); len(problems) == 0 ||
		!strings.Contains(problems[0], "provides.agent-harness@1: only a trusted extension") {
		t.Errorf("the stub from outside: %q", problems)
	}
	if ServesPort(m) {
		t.Error("the stub serves no server port")
	}
	p, ok := m.Provides[HarnessContract]
	if !ok || p.Service != "agent" || m.Origin != OriginAbox {
		t.Fatalf("stubharness is not a harness: provides %+v, origin %q", m.Provides, m.Origin)
	}
	if units := m.ServiceUnits(); len(units) != 2 || units[0] != "abox-stubharness-agent-harness-1.socket" ||
		units[1] != "abox-stubharness-agent.service" {
		t.Errorf("its units: %v", units)
	}
	// its sign-in is its manifest's auth script (cmds/harnesscmd runs it)
	if a := m.HarnessProfile().Auth; a == nil || strings.Join(a.Login, " ") != "bin/stub-auth login" {
		t.Errorf("the stub's auth: %+v", a)
	}
	if info, err := os.Stat(filepath.Join(m.Dir, "bin", "stub-auth")); err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("the stub's auth script: %v", err)
	}
	// its alias is its manifest's (cmds/harnesscmd resolves it)
	if m.HarnessProfile().Alias != "stubh" {
		t.Errorf("the stub's alias: %q", m.HarnessProfile().Alias)
	}
	// its render export and admin tree are its own; tested by apply, harnesscmd, life and runner
	// test/stubharness.test.ts
	if a := m.HarnessProfile().Admin; a == nil || a.Dir != "stubharness" || len(a.Kinds) != 2 {
		t.Errorf("the stub's admin: %+v", a)
	}
	if main, err := os.ReadFile(filepath.Join(m.Dir, "main.ts")); err != nil || !strings.Contains(string(main), "export function render(") {
		t.Errorf("the stub's render export: %v", err)
	}
	// no core file names it (clitest is the tests' helper package)
	root := filepath.Join("..", "..", "..")
	for _, top := range []string{"cli", "runner/src", "systemd", "config", "web/src"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() && (d.Name() == "testdata" || d.Name() == "node_modules" || d.Name() == "clitest") {
				return filepath.SkipDir
			}
			name := d.Name()
			if d.IsDir() || strings.HasSuffix(name, "_test.go") || strings.Contains(name, ".test.") {
				return nil
			}
			if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), "stubharness") {
				t.Errorf("%s names the stub harness", path)
			}
			return nil
		})
	}
}

// The harness's unit is the service its agent-harness@1 names, never one the core holds. The active harness is the
// configured one when its record provides the contract, else the one installed provider; with no records, the
// configured harness's own unit name.
func TestTheHarnessUnitIsItsManifests(t *testing.T) {
	cat, problems := Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"), OriginAbox)
	if problems != nil {
		t.Fatal(problems)
	}
	stub := stubHarness(t)
	for m, want := range map[*Manifest]string{stub: "abox-stubharness-agent.service", cat["claude-code"]: "abox-claude-code.service",
		cat["opencode"]: "abox-opencode.service", cat["github"]: "", nil: ""} {
		if got := HarnessUnit(m); got != want {
			t.Errorf("%v: %q, want %q", m, got, want)
		}
	}
	raw := func(dir string) json.RawMessage {
		data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	stubRaw, claudeRaw := raw(filepath.Join("testdata", "stubharness", "stubharness")), raw(filepath.Join("..", "..", "..", "extensions", "claude-code"))
	boxOf := func(status string, recs map[string]json.RawMessage) *box.Instance {
		in := &box.Instance{}
		state := State{}
		for id, m := range recs {
			state[id] = Installed{V: RecordVersion, Origin: OriginAbox, Status: status, Manifest: m}
		}
		if err := SetRecords(in, state, nil); err != nil {
			t.Fatal(err)
		}
		return in
	}
	for _, c := range []struct {
		name string
		in   *box.Instance
		id   string
		want string
	}{
		{"the stub, the configuration naming OpenCode (box.HarnessIn's default)", boxOf(StatusInstalled, map[string]json.RawMessage{"stubharness": stubRaw}), "opencode", "abox-stubharness-agent.service"},
		{"Claude Code", boxOf(StatusInstalled, map[string]json.RawMessage{"claude-code": claudeRaw}), "claude-code", "abox-claude-code.service"},
		{"both: the configuration's", boxOf(StatusInstalled, map[string]json.RawMessage{"claude-code": claudeRaw, "stubharness": stubRaw}), "claude-code", "abox-claude-code.service"},
		{"an outside record is no harness (security S4-1)", func() *box.Instance {
			in := &box.Instance{}
			if err := SetRecords(in, State{"stubharness": {V: RecordVersion, Origin: OriginOutside, Status: StatusInstalled, Manifest: stubRaw}}, nil); err != nil {
				t.Fatal(err)
			}
			return in
		}(), "opencode", "abox-opencode.service"},
		{"an outside record of the configuration's id gets no fallback unit", func() *box.Instance {
			in := &box.Instance{}
			if err := SetRecords(in, State{"stubharness": {V: RecordVersion, Origin: OriginOutside, Status: StatusInstalled, Manifest: stubRaw}}, nil); err != nil {
				t.Fatal(err)
			}
			return in
		}(), "stubharness", ""},
		{"a failed apply's record is no harness", boxOf(StatusFailed, map[string]json.RawMessage{"stubharness": stubRaw}), "opencode", "abox-opencode.service"},
		{"no record", &box.Instance{}, "claude-code", "abox-claude-code.service"},
		{"no record, no harness", nil, "", ""},
	} {
		if got := ActiveHarnessUnit(c.in, c.id); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if units := CoreUnitsFor("abox-opencode.service", []string{InputProviderEnv}); len(units[0].RestartInputs) != 1 {
		t.Errorf("CoreUnitsFor(OpenCode's): %+v", units)
	}
	if units := CoreUnitsFor("abox-stubharness-agent.service", nil); units[0].Unit != "abox-stubharness-agent.service" || !units[0].RunsUse || len(units) != 3 ||
		units[0].RestartInputs != nil {
		t.Errorf("CoreUnitsFor: %+v", units)
	}
	if units := CoreUnitsFor("", nil); len(units) != 2 || units[0].Unit != "abox-agentd.service" {
		t.Errorf("CoreUnitsFor(none): %+v", units)
	}
}
