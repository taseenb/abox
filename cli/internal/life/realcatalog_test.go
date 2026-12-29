package life

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The release's own catalog through the installer: Memory's install question.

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

func memoryAdminWorld(t *testing.T) *adminWorld {
	t.Helper()
	w := newAdminWorld(t)
	b := useRealCatalogs(t, w.env, w.run, w.a.S, w.p)
	b.ProbeProgram = w.a.Box.ProbeProgram
	w.a.Box = b
	writeTestFile(t, w.a.file(), memoryAdminConfig, 0o600)
	return w
}

func (w *adminWorld) extensionsOf() []string {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.config()))
	if err != nil {
		w.t.Fatal(err)
	}
	exts, _ := box.FieldOf(doc, "extensions").(*box.Object)
	if exts == nil {
		return nil
	}
	return exts.Keys()
}

func TestTheInstallersExtensions(t *testing.T) {
	t.Run("--ext adds what it requires first", func(t *testing.T) {
		w := memoryAdminWorld(t)
		sealDeepseek(t, w.a.Box)
		w.a.Exts = []string{"hindsight"}
		if err := w.a.extensions(w.a.file()); err != nil {
			t.Fatalf("%v\n%s", err, w.err.String())
		}
		// github is added once per box (its default in extensions/install.json)
		if got := w.extensionsOf(); !slices.Equal(got, []string{"opencode", "docker", "hindsight", "github"}) {
			t.Errorf("extensions %q", got)
		}
		for _, want := range []string{"   extensions: docker hindsight github\n", "   " + box.ModelCostNotice("Memory") + "\n"} {
			if !strings.Contains(w.out.String(), want) {
				t.Errorf("want %q in:\n%s", want, w.out.String())
			}
		}
		if len(w.prompt.Questions) != 0 {
			t.Errorf("--ext asked %q", w.prompt.Questions)
		}
		// a second run adds nothing; github's consent is said until the box has converged it
		w.out.Reset()
		if err := w.a.extensions(w.a.file()); err != nil || strings.Contains(w.out.String(), "extensions: ") ||
			!strings.HasPrefix(w.out.String(), "   adds github (GitHub), with this consent:\n") {
			t.Errorf("a second run: %v %q", err, w.out.String())
		}
	})
	t.Run("--ext of an unknown id", func(t *testing.T) {
		w := memoryAdminWorld(t)
		w.a.Exts = []string{"nope"}
		if err := w.a.extensions(w.a.file()); err == nil || !strings.Contains(err.Error(), "--ext nope: no such extension. The catalog has ") {
			t.Fatalf("err: %v", err)
		}
	})
	t.Run("Memory without a key is left out", func(t *testing.T) {
		w := memoryAdminWorld(t)
		w.a.Exts = []string{"hindsight", "docker"}
		if err := w.a.extensions(w.a.file()); err != nil {
			t.Fatal(err)
		}
		if got := w.extensionsOf(); !slices.Equal(got, []string{"opencode", "docker", "github"}) {
			t.Errorf("extensions %q", got)
		}
		if !strings.Contains(w.err.String(), "Memory is left out: Memory runs on provider deepseek, which has no key") ||
			!strings.Contains(w.err.String(), "Add it later with sudo abox ext add hindsight") {
			t.Errorf("stderr:\n%s", w.err.String())
		}
	})
	t.Run("Memory on an old Docker or a model on the local network is left out", func(t *testing.T) {
		for want, set := range map[string]func(w *adminWorld){
			"Memory runs containers, which needs Docker 28 or later, and this box has Docker 27.5.1": func(w *adminWorld) {
				w.run.On("dpkg-query").Prints("install ok installed\t5:27.5.1-1\n")
			},
			"Memory's model deepseek/deepseek-flash is at 10.0.0.5, on this box or its local network": func(w *adminWorld) {
				writeTestFile(t, w.a.file(), strings.Replace(memoryAdminConfig, "https://api.deepseek.com", "http://10.0.0.5/v1", 1), 0o600)
			},
		} {
			w := memoryAdminWorld(t)
			sealDeepseek(t, w.a.Box)
			set(w)
			w.a.Exts = []string{"hindsight"}
			if err := w.a.extensions(w.a.file()); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(w.extensionsOf(), "hindsight") || !strings.Contains(w.err.String(), "Memory is left out: "+want) {
				t.Errorf("extensions %q, stderr:\n%s", w.extensionsOf(), w.err.String())
			}
		}
	})
	for _, tc := range []struct {
		answer string
		want   []string
	}{{"y", []string{"opencode", "docker", "hindsight", "github"}}, {"YES ", []string{"opencode", "docker", "hindsight", "github"}},
		{"", []string{"opencode", "github"}}, {"n", []string{"opencode", "github"}}} {
		t.Run("the question answered "+tc.answer, func(t *testing.T) {
			w := memoryAdminWorld(t)
			sealDeepseek(t, w.a.Box)
			w.prompt.Answers = []string{tc.answer}
			if err := w.a.extensions(w.a.file()); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(w.prompt.Questions, []string{"Enable Memory (long-term memory for the agents, about 2 GB)? [y/N] "}) {
				t.Errorf("questions %q", w.prompt.Questions)
			}
			if got := w.extensionsOf(); !slices.Equal(got, tc.want) {
				t.Errorf("extensions %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("no question without a key, or when the configuration has Memory, or without a terminal", func(t *testing.T) {
		w := memoryAdminWorld(t)
		if err := w.a.extensions(w.a.file()); err != nil {
			t.Fatal(err)
		}
		if len(w.prompt.Questions) != 0 || !strings.Contains(w.out.String(), "Memory is not offered: Memory runs on provider deepseek") {
			t.Errorf("questions %q, output:\n%s", w.prompt.Questions, w.out.String())
		}
		w = memoryAdminWorld(t)
		sealDeepseek(t, w.a.Box)
		writeTestFile(t, w.a.file(), strings.Replace(memoryAdminConfig, `"extensions": {`, `"extensions": {"docker": {}, "hindsight": {}, `, 1), 0o600)
		if err := w.a.extensions(w.a.file()); err != nil || len(w.prompt.Questions) != 0 {
			t.Errorf("Memory already configured: %v %q", err, w.prompt.Questions)
		}
		w = memoryAdminWorld(t)
		sealDeepseek(t, w.a.Box)
		w.a.NonInteractive = true
		if err := w.a.extensions(w.a.file()); err != nil || len(w.prompt.Questions) != 0 || !slices.Equal(w.extensionsOf(), []string{"opencode", "github"}) {
			t.Errorf("non-interactive: %v %q %q", err, w.prompt.Questions, w.extensionsOf())
		}
	})
}
