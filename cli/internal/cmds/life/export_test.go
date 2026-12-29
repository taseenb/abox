package life_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	lifecmd "github.com/taseenb/abox/cli/internal/cmds/life"
)

const exportConfig = `{"schema_version":4,"admin_user":"tester","repos":[],"mentions":{"prefix":"/abox"},` +
	`"limits":{"max_fix_loops":2,"max_cost_per_run_usd":2,"max_cost_per_day_usd":15},"extensions":{}}` + "\n"

const exportManifest = `{"schema":"abox/instance@1","schema_version":1,"install_id":"0b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6",
"admin":{"name":"tester","home":"/home/tester"},"paths":[{"path":"/opt/abox","kind":"tree","provenance":"created"}],
"units":["abox-agentd.service"],"secrets":{"key":"host","items":[{"name":"github_token","file":"/etc/credstore.encrypted/abox-github-token.cred","provenance":"created"}]},
"packages":[{"name":"jq","provenance":"created"}],"apt_sources":[],
"account":{"name":"abox","uid":1001,"group":"abox","home":"/home/abox","marker":"abox-service-account"}}` + "\n"

func exportWorld(t *testing.T) (root string, run func(args ...string) (int, string, string)) {
	t.Helper()
	root = clitest.MakeBox(t, t.TempDir())
	write := func(rel, body string, mode os.FileMode) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/abox/instance.json", exportManifest, 0o644)
	write("etc/abox/config.json", exportConfig, 0o644)
	write("home/tester/.abox/config.json", exportConfig, 0o600)
	write("opt/abox/VERSION", "0.5.7-dev\n", 0o644)
	run = func(args ...string) (int, string, string) {
		h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester"})
		h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + root + "/home/tester:/bin/bash\n")
		h.Runner.On("getent", "passwd").Exits(2)
		h.Runner.On("getent", "group").Exits(2)
		reg := cli.NewRegistry()
		reg.Add(lifecmd.Commands()...)
		code := h.Run(reg, args...)
		return code, h.Out.String(), h.Err.String()
	}
	return root, run
}

func TestExportWritesTheSanitizedDocument(t *testing.T) {
	root, run := exportWorld(t)
	dir := filepath.Join(root, "exported")
	code, out, errs := run("export", "--dir", dir)
	file := filepath.Join(dir, "abox-export.json")
	// no harness, no place for a model: no model warning
	if code != 0 || out != "✓ config.json checked, the manifest's secrets left out\nExported to "+file+"\n" || errs != "" {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), ".cred") || strings.Contains(string(data), `"file"`) || strings.Contains(string(data), `"paths"`) {
		t.Errorf("the export carries what it must not:\n%s", data)
	}
	var doc struct {
		Schema   string          `json:"schema"`
		Version  string          `json:"abox_version"`
		Config   json.RawMessage `json:"config"`
		Instance struct {
			Account map[string]any `json:"account"`
			Secrets struct {
				Key   string              `json:"key"`
				Items []map[string]string `json:"items"`
			} `json:"secrets"`
		} `json:"instance"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != "abox/export@1" || doc.Version != "0.5.7-dev" || doc.Instance.Secrets.Key != "host" ||
		len(doc.Instance.Secrets.Items) != 1 || doc.Instance.Secrets.Items[0]["name"] != "github_token" || doc.Instance.Account["name"] != "abox" {
		t.Errorf("%s", data)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, file: 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, info, err)
		}
	}
}

func TestExportNeverWritesThroughALink(t *testing.T) {
	root, run := exportWorld(t)
	dir := filepath.Join(root, "exported")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "elsewhere")
	if err := os.WriteFile(target, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "abox-export.json")); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := run("export", "--dir", dir); code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	if data, _ := os.ReadFile(target); string(data) != "keep\n" {
		t.Error("the export was written through the link")
	}
	if info, err := os.Lstat(filepath.Join(dir, "abox-export.json")); err != nil || !info.Mode().IsRegular() {
		t.Errorf("%v %v", info, err)
	}
}

func TestExportRefusals(t *testing.T) {
	root, run := exportWorld(t)
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"export"}, 2, "abox: export needs --dir DIR\n"},
		{[]string{"export", "--bogus"}, 2, "abox: unknown option: --bogus\n"},
		{[]string{"export", "--dir", root + "/x", "extra"}, 2, "abox: export takes no arguments, got \"extra\"\n"},
	} {
		code, _, errs := run(c.args...)
		if code != c.code || !strings.HasPrefix(errs, c.err) {
			t.Errorf("%v: %d %q", c.args, code, errs)
		}
	}
	if code, out, _ := run("export", "--help"); code != 0 || !strings.HasPrefix(out, "usage: abox export ") || !strings.Contains(out, "--dir DIR") {
		t.Errorf("help: %d %q", code, out)
	}
	cfg := filepath.Join(root, "home/tester/.abox/config.json")
	if err := os.WriteFile(cfg, []byte(`{"schema_version":4,"repos":"nope"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := run("export", "--dir", root+"/x")
	if code != 1 || !strings.HasPrefix(errs, cfg+": schema 4 validation failed\n") || !strings.HasSuffix(errs, "abox: "+cfg+" is not valid. Run abox config validate\n") {
		t.Errorf("invalid: %d %q", code, errs)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := run("export", "--dir", root+"/x"); code != 1 || errs != "abox: no admin configuration at "+cfg+". Run the installer first\n" {
		t.Errorf("missing: %d %q", code, errs)
	}
	if _, err := os.Stat(root + "/x"); !os.IsNotExist(err) {
		t.Error("a refused export made its directory")
	}
}

func TestBackupArguments(t *testing.T) {
	root, run := exportWorld(t)
	for _, c := range []struct {
		args []string
		code int
		out  string
	}{
		{[]string{"backup", "extra"}, 2, "abox: backup takes no arguments, got \"extra\"\n"},
		{[]string{"backup", "--skip", "a", "--skip", "b"}, 1, "abox: --skip a: not an installed extension with a data.backup hook\n"},
		{[]string{"backup", "--out", root + "/x"}, 0, "Archive: " + root + "/x/abox-"},
		{[]string{"restore", "a", "b"}, 2, "abox: restore takes at most one archive\n"},
		{[]string{"restore", "--dry-run"}, 1, "abox: no archive in " + root + "/var/backups/abox: name one\n"},
	} {
		code, out, errs := run(c.args...)
		if code != c.code || !strings.Contains(out+errs, c.out) {
			t.Errorf("%v: %d %q %q", c.args, code, out, errs)
		}
	}
}
