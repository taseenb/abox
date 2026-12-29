package life

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// A manifest that does not read strictly is refused by name before anything is removed: a field of the wrong type
// read as empty would keep a unit or remove too little.
func TestUninstallRefusesAMistypedManifestByName(t *testing.T) {
	for _, c := range []struct{ old, new, want string }{
		{`"units":[]`, `"units":"x"`, "units: not a list"},
		{`"paths":[]`, `"paths":[{"path":3}]`, "paths.0.path: not a string"},
		{`"units":[]`, `"units":[],"account":{"name":"abox","uid":"1001"}`, "account.uid: not a number"},
		{`"units":[]`, `"units":[],"unknown":1`, `unknown key "unknown"`},
		{`"schema_version":1`, `"schema_version":2`, `schema "abox/instance@1" version 2`},
	} {
		u, p, run := runWorld(t, "")
		editInstance(t, p, c.old, c.new)
		kept := filepath.Join(p.Systemd, "abox-agentd.service")
		if err := os.MkdirAll(p.Systemd, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(kept, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		u.Opt = UninstallOptions{Yes: true}
		err := u.Run()
		if err == nil || !strings.Contains(err.Error(), p.Instance+" exists but is not a valid abox/instance@1 manifest (") ||
			!strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.new, err)
		}
		for _, f := range []string{p.Instance, kept} {
			if _, err := os.Stat(f); err != nil {
				t.Errorf("%s: %s removed", c.new, f)
			}
		}
		if calls := run.Calls(); len(calls) != 0 {
			t.Errorf("%s: ran %v", c.new, calls)
		}
	}
}

// The dry run over every key says the golden's lists (-update writes it).
func TestUninstallDryRunOverEveryKey(t *testing.T) {
	u, p, _ := runWorld(t, "")
	fixture, err := os.ReadFile("../box/testdata/instance.json")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.ReplaceAll(string(fixture), `": "/`, `": "`+p.Root+`/`)
	if err := os.WriteFile(p.Instance, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := box.ReadInstance([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	// what it records is there, so the dry run names each
	made := []string{in.Secrets.Items[0].File}
	for _, f := range in.Files {
		made = append(made, f.Path)
	}
	for _, unit := range in.Units {
		made = append(made, filepath.Join(p.Systemd, unit))
	}
	for _, f := range made {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, opt := range []UninstallOptions{{DryRun: true}, {DryRun: true, PurgePackages: true, PurgeConfig: true, KeepCredentials: true}} {
		u.Opt = opt
		fmt.Fprintf(u.S.Out, "--- %+v\n", opt)
		if err := u.Run(); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.ReplaceAll(u.S.Out.(*bytes.Buffer).String()+"--- stderr\n"+u.S.Err.(*bytes.Buffer).String(), p.Root, "ROOT")
	clitest.Golden(t, "uninstall-dry.txt", got)
}
