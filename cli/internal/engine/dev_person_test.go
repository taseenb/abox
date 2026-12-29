package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// firstParty: the repository's own manifest of id.
func firstParty(t *testing.T, id string) *ext.Manifest {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("../../../extensions", id))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The person's environment has mise's shims and its trust path with the person's own home (workspace and work), and
// nothing of Docker's (agents.person false: its daemon is the agents').
func TestThePersonHasMiseAndNotDocker(t *testing.T) {
	w, dev := devWorld(t)
	mkhome(t, dev)
	for _, id := range []string{"mise", "docker"} {
		if err := w.e.convergeDev(id, firstParty(t, id), nil); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	environ := ext.DevEnviron(w.state(), w.e.B.Dev(), w.p.Tree)
	if !slices.Contains(environ, "MISE_TRUSTED_CONFIG_PATHS="+dev+"/workspace:"+dev+"/work") {
		t.Errorf("mise's trust path: %q", environ)
	}
	for _, kv := range environ {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok && !slices.Contains(strings.Split(path, ":"), dev+"/.local/share/mise/shims") {
			t.Errorf("mise's shims are not on the PATH: %s", kv)
		}
		if strings.HasPrefix(kv, "DOCKER_") {
			t.Errorf("Docker's variable in the person's environment: %s", kv)
		}
	}
	if _, err := os.Stat(filepath.Join(dev, ".config/docker")); !os.IsNotExist(err) {
		t.Errorf("Docker's agents.dirs in the person's home: %v", err)
	}
	if r := w.state()["docker"].All(); r.Dev != nil {
		t.Errorf("a record of Docker for the person: %+v", r.Dev)
	}
}

// agents.person false: the next converge of an extension the person had a record of sweeps it; the agents' stays.
func TestAgentsPersonFalseSweepsThePersonsRecord(t *testing.T) {
	w, dev := devWorld(t)
	mkhome(t, dev)
	w.mustApply(w.desired(extTestConfig))
	if r := w.state()["ext-test"].All(); r.Dev == nil {
		t.Fatalf("no record for the person: %+v", r)
	}
	no := false
	w.e.Cat["ext-test"].Agents.Person = &no
	w.mustApply(w.desired(`{"extensions": {"ext-test": {"greeting": "hello", "ports": {"api": 18080}}}}`))
	r := w.state()["ext-test"].All()
	if r.Dev != nil {
		t.Errorf("the person's record stayed: %+v", r.Dev)
	}
	if r.Agents == nil || r.Agents.Env["EXT_TEST_HOME"] != w.home+"/.config/ext-test" {
		t.Errorf("the agents' record: %+v", r.Agents)
	}
	if path, env := w.state().Dev(); len(path)+len(env) != 0 {
		t.Errorf("the person's environment: %q %v", path, env)
	}
}

// A rollback's Extensions (no Box) reads the recorded person's account, a name other than the default.
func TestARollbackFindsTheRecordedPerson(t *testing.T) {
	w, _ := devWorld(t)
	instance := `{"schema":"abox/instance@1","schema_version":1,"dev_account":{"name":"pat","uid":2001,"group":"staff",` +
		`"home":"/srv/pat","marker":"abox-dev-account"}}` + "\n"
	if err := os.WriteFile(w.p.Instance, []byte(instance), 0o644); err != nil {
		t.Fatal(err)
	}
	e := *w.e
	e.B = nil
	if got := e.devAccount(); got.User != "pat" || got.UID != "2001" || got.Home != "/srv/pat" {
		t.Errorf("the person's account: %+v", got)
	}
}
