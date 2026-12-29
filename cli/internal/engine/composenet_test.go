package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const composeConfig = `{"extensions": {"docker": {}, "ext-test": {}}}`

// networks answers docker's network ls and inspect: bridge "" is a network that Docker named itself, "-" none.
func (w *extWorld) networks(bridge *string) {
	w.run.On("docker", "network", "ls").Responds(func(sys.Cmd) sys.Result {
		if *bridge == "-" {
			return sys.Result{}
		}
		return sys.Result{Stdout: []byte("n1\n")}
	})
	w.run.On("docker", "network", "inspect").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte("abox-ext-test_default " + *bridge + "\n")}
	})
	w.run.On("docker", "ps", "--filter", "network=abox-ext-test_default").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte("abox-ext-test-app-1\tabox-ext-test\n" + w.guests)}
	})
}

func (w *extWorld) count(call string) (n int) {
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, call) {
			n++
		}
	}
	return n
}

// A project on a network without the mark is taken down once, before its start; its volumes stay.
func TestAProjectMovesToItsBridgeOnce(t *testing.T) {
	const down, start = "docker compose -p abox-ext-test down", "systemctl restart abox-ext-test.service"
	w := newExtWorld(t)
	dockerExtTest(w, map[string]any{}, true)
	bridge := "-"
	w.networks(&bridge)
	w.run.On("docker", "info")
	w.run.On("docker", "compose").Responds(func(sys.Cmd) sys.Result { bridge = "-"; return sys.Result{} })
	w.onSystemctl = func(c sys.Cmd) sys.Result {
		if slices.Contains(c.Args, "restart") && slices.Contains(c.Args, "abox-ext-test.service") {
			bridge = ext.Bridge("ext-test")
		}
		return sys.Result{}
	}
	w.mustApply(w.desired(composeConfig))
	if n := w.count(down); n != 0 {
		t.Fatalf("%d take-downs of a new project", n)
	}

	bridge = "" // as an earlier abox left it
	starts := w.count(start)
	w.edit("ext-test", func(m map[string]any) { m["version"] = "1.0.1" })
	w.mustApply(w.desired(composeConfig))
	calls := w.run.Calls()
	at := slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, down) })
	if w.count(down) != 1 || strings.Contains(calls[at], "-v") || w.count(start) != starts+1 || !slices.Contains(calls[at:], start) {
		t.Fatalf("not one take-down, then one start: %q", calls)
	}
	if !strings.Contains(w.text(), "the Compose project abox-ext-test moves to its own bridge "+ext.Bridge("ext-test")) {
		t.Errorf("not said:\n%s", w.text())
	}

	w.edit("ext-test", func(m map[string]any) { m["version"] = "1.0.2" })
	w.mustApply(w.desired(composeConfig))
	if n := w.count(down); n != 1 {
		t.Errorf("%d take-downs after the next converge", n)
	}
}

func TestATakeDownThatFailsNamesTheExtensionAndTheCommand(t *testing.T) {
	const repair = "could not be taken down to move to its own bridge"
	for name, exit := range map[string]int{"compose fails": 1, "the network stays": 0} {
		w := newExtWorld(t)
		dockerExtTest(w, map[string]any{}, true)
		bridge := ""
		w.networks(&bridge)
		w.run.On("docker", "info")
		w.run.On("docker", "compose").Exits(exit)
		err := w.e.Apply(w.desired(composeConfig))
		if err == nil || !strings.Contains(err.Error(), "ext-test") || !strings.Contains(err.Error(), repair) ||
			!strings.Contains(err.Error(), "Run sudo docker compose -p abox-ext-test down --remove-orphans, then sudo abox config sync") {
			t.Errorf("%s: %v", name, err)
		}
		if w.run.Called("systemctl restart abox-ext-test.service") {
			t.Errorf("%s: started all the same", name)
		}
	}
}

// An old Docker refuses an install and an update before anything changes.
func TestAnOldDockerRefusesAComposeExtension(t *testing.T) {
	const old = "needs Docker 28 or later, and this box has Docker 27.5.1"
	w := newExtWorld(t)
	dockerExtTest(w, map[string]any{}, true)
	version := "5:27.5.1-1"
	w.run.On("dpkg-query", "-W", `-f=${Status}\t${Version}\n`, "docker-ce").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte("install ok installed\t" + version + "\n")}
	})
	bridge := ext.Bridge("ext-test")
	w.networks(&bridge)
	refused := func(when string) {
		t.Helper()
		if lines := w.e.Refusals(w.config(composeConfig)); len(lines) != 1 || !strings.Contains(lines[0], "extensions.ext-test: ") || !strings.Contains(lines[0], old) {
			t.Errorf("%s: %q", when, lines)
		}
	}
	refused("an install")
	if len(w.state()) != 0 {
		t.Errorf("recorded: %v", w.state())
	}
	version = "5:28.0.1-1"
	w.mustApply(w.desired(composeConfig))
	version = "5:27.5.1-1"
	if lines := w.e.Refusals(w.config(composeConfig)); lines != nil {
		t.Errorf("nothing to change: %q", lines)
	}
	w.edit("ext-test", func(m map[string]any) { m["version"] = "1.0.1" })
	refused("an update")
}

// A model on the local network: an install and a change to it are refused, also through the agents' default model; an
// installed one that has it still converges, with an update too.
func TestAModelOnTheLocalNetworkIsRefusedWhenItIsChosen(t *testing.T) {
	w := newExtWorld(t)
	dockerExtTest(w, map[string]any{}, true)
	w.withModel()
	writeTestFile(t, w.e.B.Store.File("provider_mine"), "sealed", 0o600)
	writeTestFile(t, w.e.B.Store.File("provider_near"), "sealed", 0o600)
	bridge := ext.Bridge("ext-test")
	w.networks(&bridge)
	text := func(model string) string {
		return `{"providers": {"near": {"settings": {"baseURL": "http://192.168.1.20:11434/v1"}, "env": ["NEAR_KEY"], "models": {"m1": {"modelID": "m-1"}}},
  "mine": {"settings": {"baseURL": "https://203.0.113.7/v1"}, "env": ["MINE_KEY"], "models": {"m1": {"modelID": "m-1"}}}},
  "extensions": {"docker": {}, "ext-test": {}, "opencode": {"models": {"default": "` + model + `"}}}}`
	}
	check := func(when, model string, want ...string) {
		t.Helper()
		if lines := w.e.Refusals(w.config(text(model))); !slices.Equal(lines, want) {
			t.Errorf("%s: %q, want %q", when, lines, want)
		}
	}
	apply := func(model string) {
		t.Helper()
		desired, err := w.e.desiredFor(w.config(text(model)))
		if err != nil {
			t.Fatal(err)
		}
		w.mustApply(desired)
		writeTestFile(t, w.p.ConfigDeployed, text(model), 0o644)
	}
	const why = "ERROR: extensions.ext-test: Test extension's model near/m1 is at 192.168.1.20, on this box or its local network, which an " +
		"extension's containers cannot reach. Set extensions.ext-test.llm to a model of a provider on the internet"
	check("the install", "near/m1", why)
	check("an install with a model on the internet", "mine/m1")
	apply("mine/m1")
	check("the default model changes", "near/m1", why)

	// installed with it (by an abox that did not refuse it): an update passes
	writeTestFile(t, w.p.ConfigDeployed, text("near/m1"), 0o644)
	check("it was there", "near/m1")
	w.edit("ext-test", func(m map[string]any) { m["version"] = "1.0.1" })
	check("it was there, with an update", "near/m1")
	apply("near/m1")
	check("away from it", "mine/m1")
}

// Somebody else's container on the old network: named with its command, while the project still runs.
func TestAForeignContainerOnTheOldNetworkIsNamedFirst(t *testing.T) {
	w := newExtWorld(t)
	dockerExtTest(w, map[string]any{}, true)
	bridge := ""
	w.networks(&bridge)
	w.run.On("docker", "info")
	w.guests = "admin\t\nother-db-1\tother\n"
	err := w.e.Apply(w.desired(composeConfig))
	const want = "the network abox-ext-test_default also has the container admin and the container other-db-1, which is not the project's. " +
		"The project was not changed. Run sudo docker network disconnect abox-ext-test_default admin, then sudo docker network disconnect " +
		"abox-ext-test_default other-db-1, then sudo abox config sync"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%v", err)
	}
	if w.count("docker compose") != 0 || w.run.Called("systemctl restart abox-ext-test.service") {
		t.Errorf("the project was touched: %q", w.run.Calls())
	}
}

// A bind source that became a link, or that passes through one, stops the start; a link elsewhere does not.
func TestALinkInABindSourceStopsTheStart(t *testing.T) {
	for name, c := range map[string]struct {
		link string
		stop bool
	}{"the source": {"/var/lib/ext-test/a/b", true}, "a folder on the way": {"/var/lib/ext-test/a", true}, "beside it": {"/var/lib/ext-test/other", false}} {
		w := newExtWorld(t)
		dockerExtTest(w, map[string]any{}, true)
		writeTestFile(t, filepath.Join(w.catalog, "ext-test", ext.ComposeFile), "services:\n  app:\n    image: x\n    volumes:\n      - /var/lib/ext-test/a/b:/b\n"+
			ext.ComposeNetworks, 0o644)
		w.edit("ext-test", func(map[string]any) {}) // read the catalog again
		bridge := ext.Bridge("ext-test")
		w.networks(&bridge)
		w.run.On("docker", "info")
		link := w.root + c.link
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal(err)
		}
		err := w.e.Apply(w.desired(composeConfig))
		if c.stop != (err != nil && strings.Contains(err.Error(), c.link+" is a symbolic link, and the Compose file of Test extension uses this path")) || !c.stop && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if started := w.run.Called("systemctl restart abox-ext-test.service"); started == c.stop {
			t.Errorf("%s: started %v", name, started)
		}
	}
}
