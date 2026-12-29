package engine

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The locality guard: a unit depends only on its own manifest. Adding, removing, re-adding and purging an unrelated
// extension via config sync touches no other extension's unit and restarts neither agentd nor the server; a change that
// owes the server a restart waits for the run in flight.

// dockerFixture: a unit its package ships, an agents' service abox writes, data folders.
const dockerFixture = `{"id": "docker", "version": "1.0.0", "name": "Docker", "description": "The engine, for the engine's tests.", "icon": "icon.png",
  "packages": {"apt": ["docker-ce"], "units": ["docker.service"]},
  "services": {"docker": {"as": "agents", "run": ["/usr/bin/dockerd-rootless.sh"], "restart": "always"}},
  "data": {"dirs": ["/var/lib/docker", "~/.local/share/docker"]}}`

func outsideHello() map[string][]byte {
	return map[string][]byte{"extension.json": []byte(`{"id": "outside-hello", "version": "1.0.0", "name": "Hello",
  "description": "An unrelated outside extension.", "services": {"outside-hello": {"run": ["/bin/hello"]}},
  "data": {"dirs": ["/var/lib/outside-hello"]}}`)}
}

func outsideTools() map[string][]byte {
	return map[string][]byte{"extension.json": []byte(`{"id": "outside-tools", "version": "1.0.0", "name": "Tools",
  "description": "Tools on the agents' PATH, which the OpenCode server runs with.",
  "agents": {"path": ["/opt/abox/tools/outside-tools/bin"]}}`)}
}

// localityWorld: a box config sync runs on, with ext-test and the Docker fixture in its catalog.
func localityWorld(t *testing.T) (w *extWorld, b *apply.Box, source string) {
	t.Helper()
	w = newExtWorld(t)
	repo := repoRoot(t)
	src := t.TempDir()
	for _, dir := range []string{"config", "systemd"} {
		if err := os.Symlink(filepath.Join(repo, dir), filepath.Join(src, dir)); err != nil {
			t.Fatal(err)
		}
	}
	cat := apply.CatalogDir(src)
	if err := sys.CopyTree(w.catalog, cat); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(cat, "docker", ext.ManifestFile), dockerFixture, 0o644)
	writeIcon(t, filepath.Join(cat, "docker"))
	writeHarnessStub(t, cat)
	w.catalog, w.e.Dir = cat, cat
	unwrapHooks(w.run, cat)
	w.run.On("dpkg-query", "-L", "docker-ce").Prints("/usr/lib/systemd/system/docker.service\n")
	for _, tool := range []string{"rsync", "chmod", "bash"} {
		w.run.On(tool)
	}
	for k, v := range map[string]string{"ABOX_SRC": src, "OPENCODE_BIN_PATH": filepath.Join(repo, "tests", "stubs", "opencode"),
		"TMPDIR": t.TempDir(), "ABOX_UID_NUM": "1001", "PATH": os.Getenv("PATH")} {
		w.env[k] = v
	}
	for _, dir := range []string{w.p.Bin, filepath.Join(w.home, ".config", "systemd", "user"), filepath.Join(w.home, "workspace"),
		filepath.Join(w.p.Home, "workspace")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, unit := range []string{"abox-opencode.service", "abox-agentd.service"} {
		writeTestFile(t, filepath.Join(w.p.Systemd, unit), "unit\n", 0o644)
	}
	b = apply.New(context.Background(), w.e.S, w.p, false)
	b.LookupAccount = w.e.B.LookupAccount
	if b.Src != src {
		t.Fatalf("the box's source is %s, want %s", b.Src, src)
	}
	writeTestFile(t, b.Store.File("provider_deepseek"), "sealed", 0o600)
	w.e.B = b
	b.Extensions, b.ExtensionsPlan, b.ExtensionsCheck = w.e.Converge, w.e.PlanChanges, w.e.Refusals
	return w, b, filepath.Join(w.root, "home", "tester", ".abox", "config.json")
}

func localityConfig(extensions string) string {
	return strings.Replace(memoryAdminConfig, `"extensions": {`, `"extensions": {`+extensions+`, `, 1)
}

// theirUnits: ext-test's and Docker's unit files with their times: what no other extension may write.
func theirUnits(t *testing.T, w *extWorld) map[string]string {
	t.Helper()
	out := map[string]string{}
	user := filepath.Join(w.home, ".config", "systemd", "user")
	for _, pattern := range []string{filepath.Join(w.p.Systemd, "abox-ext-test*"), filepath.Join(w.p.Systemd, "abox-docker*"),
		filepath.Join(user, "ext-test-*"), filepath.Join(user, "docker*")} {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			out[p] = info.ModTime().UTC().Format(time.RFC3339Nano) + "\n" + w.read(p)
		}
	}
	return out
}

var stopsOrRestarts = regexp.MustCompile(`\b(restart|try-restart|reload-or-restart|stop|kill|disable)\b`)

// Each step is a config sync: ext-test's and Docker's units keep their bytes and times, nothing restarts them, agentd or
// the server. The last row's change is the server's: owed while a run is in flight.
func TestAnUnrelatedExtensionTouchesNoOtherUnit(t *testing.T) {
	w, b, source := localityWorld(t)
	configApply := func(t *testing.T, extensions string) {
		t.Helper()
		writeTestFile(t, source, localityConfig(extensions), 0o600)
		w.out.Reset()
		if err := b.Apply(source, false); err != nil {
			t.Fatalf("config sync: %v\n%s", err, w.text())
		}
	}
	const base = `"docker": {}, "ext-test": {"greeting": "hi", "ports": {"api": 18080}}`
	w.addOutside("outside-hello", outsideHello())
	w.addOutside("outside-tools", outsideTools())
	// settled: the first apply installs both and restarts the core units it rendered; the second changes nothing
	configApply(t, base)
	configApply(t, base)
	theirs := theirUnits(t, w)
	if len(theirs) != 6 { // ext-test's four (its trigger@1 provider and its socket), Docker's and ext-test's user units
		t.Fatalf("ext-test's and Docker's units: %v", slices.Sorted(maps.Keys(theirs)))
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for p := range theirs {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	theirs = theirUnits(t, w)
	agentd := filepath.Join(w.p.Systemd, "abox-agentd.service")
	server := filepath.Join(w.p.Systemd, "abox-opencode.service")
	agentdUnit, serverUnit := w.read(agentd), w.read(server)

	for _, c := range []struct {
		name       string
		extensions string
		purge      string
		running    bool
		hello      bool // outside-hello's unit is there after the step
		owed       bool // the server's restart is owed, not done
	}{
		{name: "add outside-hello", extensions: base + `, "outside-hello": {}`, hello: true},
		{name: "remove outside-hello", extensions: base},
		{name: "add outside-hello again", extensions: base + `, "outside-hello": {}`, hello: true},
		{name: "purge outside-hello", extensions: base, purge: "outside-hello"},
		// the agents' PATH is in the harness's unit too, re-rendered by its own converge: no core unit changes
		{name: "add agents' tools while a run is in flight", extensions: base + `, "outside-tools": {}`, running: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.running {
				writeTestFile(t, filepath.Join(box.AgentdStateDir(w.p), "status.json"),
					`{"state":"running","runs":[{"run_id":"r","source":"github","thread":"o/r#8","repo":"o/r","phase":"building"}]}`+"\n", 0o600)
			}
			mark := len(w.run.Calls())
			configApply(t, c.extensions)
			if c.purge != "" {
				if err := w.e.Remove(c.purge, true); err != nil {
					t.Fatalf("purge: %v\n%s", err, w.text())
				}
				if _, err := os.Stat(filepath.Join(w.root, "var", "lib", c.purge)); err == nil {
					t.Errorf("the purge kept %s's data", c.purge)
				}
			}
			calls := w.run.Calls()[mark:]
			for _, call := range calls {
				for _, unit := range []string{"ext-test", "docker", "abox-agentd.service", "abox-opencode.service"} {
					if strings.Contains(call, unit) && stopsOrRestarts.MatchString(call) {
						t.Errorf("%s: %s", unit, call)
					}
				}
			}
			if got := theirUnits(t, w); !maps.Equal(got, theirs) {
				t.Errorf("ext-test's or Docker's units were written:\n got %v\nwant %v", got, theirs)
			}
			if got := w.read(agentd); got != agentdUnit {
				t.Errorf("agentd's unit changed:\n%s", got)
			}
			if _, err := os.Stat(filepath.Join(w.p.Systemd, "abox-outside-hello.service")); (err == nil) != c.hello {
				t.Errorf("outside-hello's unit there: %v, want %v", err == nil, c.hello)
			}
			owed := filepath.Join(w.p.Etc, "restart-owed")
			_, err := os.Stat(owed)
			if !c.owed {
				if err == nil || w.read(server) != serverUnit {
					t.Errorf("the server's unit changed or its restart is owed (%v)", err)
				}
				if !strings.Contains(w.out.String(), "the units and the configuration are unchanged, so the server and daemon were not restarted") {
					t.Errorf("not said:\n%s", w.text())
				}
				return
			}
			if err != nil || !strings.Contains(w.read(server), "/opt/abox/tools/outside-tools/bin") {
				t.Errorf("owed %v; the server's unit:\n%s", err, w.read(server))
			}
			if !strings.Contains(w.out.String(), "abox-opencode.service: restart when 1 run finishes (unit); new runs wait") {
				t.Errorf("not said:\n%s", w.text())
			}
		})
	}
}
