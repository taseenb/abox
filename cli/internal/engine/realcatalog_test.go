package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The release's catalog through the engine: Memory refuses an install without model or key, failing the plan and the
// config check before any deploy.

const memoryAdminConfig = `{"schema_version": 4, "admin_user": "tester", "repos": [], "mentions": {"prefix": "/abox"}, ` +
	`"providers": {"deepseek": {"env": ["DEEPSEEK_API_KEY"], "settings": {"baseURL": "https://api.deepseek.com"}, ` +
	`"models": {"deepseek-flash": {"modelID": "deepseek-m7", "name": "M7"}}}}, ` +
	`"limits": {"max_fix_loops": 2, "max_cost_per_run_usd": 2, "max_cost_per_day_usd": 15}, ` +
	`"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func useRealCatalogs(t *testing.T, env map[string]string, run *systest.FakeRunner, s sys.Session, p box.Paths) *apply.Box {
	t.Helper()
	root := repoRoot(t)
	stub := filepath.Join(root, "tests", "stubs", "opencode")
	env["ABOX_SRC"] = root
	env["OPENCODE_BIN_PATH"] = stub
	run.CatalogServes(stub, "opencode")
	for _, c := range []struct{ op, file string }{{"integration.list", "integration-list.json"}, {"provider.list", "provider-list.json"}} {
		data, err := os.ReadFile(filepath.Join(root, "tests", "fixtures", "opencode", c.file))
		if err != nil {
			t.Fatal(err)
		}
		run.On(stub, "api", c.op).Prints(string(data))
	}
	b := apply.New(context.Background(), s, p, false)
	b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	return b
}

func sealDeepseek(t *testing.T, b *apply.Box) {
	t.Helper()
	writeTestFile(t, b.Store.File("provider_deepseek"), "sealed", 0o600)
}

func TestARefusedMemoryFailsThePlanAndTheCheckBeforeAnyDeploy(t *testing.T) {
	w := newExtWorld(t)
	s := w.e.S
	b := useRealCatalogs(t, w.env, w.run, s, w.p)
	e := &Extensions{Ctx: context.Background(), S: s, P: w.p, B: b, Pkgs: w.pkgs, Dir: filepath.Join(repoRoot(t), "extensions")}
	doc, err := box.ParseDoc([]byte(strings.Replace(memoryAdminConfig, `"extensions": {`, `"extensions": {"docker": {}, "hindsight": {}, `, 1)))
	if err != nil {
		t.Fatal(err)
	}
	cfg := box.ConfigFrom(doc)
	lines := e.Refusals(cfg)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "ERROR: extensions.hindsight: Memory runs on provider deepseek, which has no key. Run sudo abox provider login deepseek") {
		t.Fatalf("refusals: %q", lines)
	}
	desired, err := e.desiredFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Plan(desired); err == nil || !strings.Contains(err.Error(), "extension hindsight: Memory runs on provider deepseek") {
		t.Fatalf("plan: %v", err)
	}

	b.ExtensionsCheck = e.Refusals
	source := filepath.Join(w.root, "home", "tester", ".abox", "config.json")
	writeTestFile(t, source, strings.Replace(memoryAdminConfig, `"extensions": {`, `"extensions": {"docker": {}, "hindsight": {}, `, 1), 0o600)
	if err := b.Apply(source, false); err == nil || !strings.Contains(err.Error(), "nothing was deployed") {
		t.Fatalf("apply: %v\n%s", err, w.text())
	}
	if !strings.Contains(w.err.String(), "ERROR: extensions.hindsight: Memory runs on provider deepseek") {
		t.Errorf("stderr:\n%s", w.text())
	}
	if _, err := os.Stat(w.p.ConfigDeployed); err == nil {
		t.Error("a refused configuration was deployed")
	}

	sealDeepseek(t, b)
	if lines := e.Refusals(cfg); lines != nil {
		t.Errorf("with a key: %q", lines)
	}
	if err := os.Remove(b.Store.File("provider_deepseek")); err != nil {
		t.Fatal(err)
	}
	if err := e.update("hindsight", func(inst *ext.Installed) { inst.Version, inst.Status = "1.0.0", ext.StatusInstalled }); err != nil {
		t.Fatal(err)
	}
	if lines := e.Refusals(cfg); len(lines) != 1 || !strings.HasPrefix(lines[0], "ERROR: extensions.hindsight: Memory runs on provider deepseek, which has no key") {
		t.Errorf("an update of Memory: %q", lines)
	}
}
