package creds

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testkey"
)

// --json: the result alone on stdout, lines on stderr; no output, audit trail or probes.json holds a fixture's value.

var (
	fixtureToken = testkey.Of("classic", "S1fixtureToken0123456789abc")
	fixtureKey   = testkey.Of("openai", "S1fixtureKey012345")
)

func (w *world2) withState() {
	w.t.Helper()
	for _, dir := range []string{"var/lib/abox", "etc/abox"} {
		if err := os.MkdirAll(filepath.Join(w.root, dir), 0o755); err != nil {
			w.t.Fatal(err)
		}
	}
	cfg := `{"providers": {"acme": {"env": ["ACME_API_KEY"]}}}` + "\n"
	if err := os.WriteFile(filepath.Join(w.root, "etc", "abox", "config.json"), []byte(cfg), 0o644); err != nil {
		w.t.Fatal(err)
	}
	w.h.Runner.On("systemctl").Exits(1)
}

func (w *world2) write(name, content string) string {
	w.t.Helper()
	path := filepath.Join(w.root, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return path
}

func (w *world2) swept(outputs ...string) {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "secret-sweep.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	var list struct {
		Values [][]string `json:"values"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		w.t.Fatal(err)
	}
	texts := append([]string(nil), outputs...)
	for _, f := range []string{"var/lib/abox/probes.json", "var/log/abox/admin.jsonl"} {
		if data, err := os.ReadFile(filepath.Join(w.root, f)); err == nil {
			texts = append(texts, string(data))
		}
	}
	for _, parts := range list.Values {
		v := strings.Join(parts, "")
		for i, text := range texts {
			if strings.Contains(text, v) {
				w.t.Errorf("text %d holds a fixture's secret value", i)
			}
		}
	}
}

func TestTheWriteVerbsAnswerJSON(t *testing.T) {
	w := newBox(t)
	w.withState()
	w.h.Runner.On("systemd-run").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte("login=octocat\nexpires_in_days=30\n")}
	})
	var outs []string
	run := func(golden string, args ...string) string {
		t.Helper()
		code, out, errOut := w.run(args...)
		outs = append(outs, out, errOut)
		if code != 0 {
			t.Fatalf("%v: exit %d: %s%s", args, code, out, errOut)
		}
		if golden != "" {
			clitest.Golden(t, golden, out)
		}
		return errOut
	}
	run("provider-login-acme.json", "provider", "login", "acme", "--secret-file", w.write("k.env", "provider_acme="+fixtureKey+"\n"),
		"--no-test", "--json")
	run("provider-logout-acme.json", "provider", "logout", "acme", "--json")

	_, out, _ := w.run("auth", "status", "--json")
	outs = append(outs, out)
	var st struct {
		Credentials []struct {
			Name string `json:"name"`
		} `json:"credentials"`
	}
	// no extension and no key: an empty list (the OpenCode server's password is the opencode extension's)
	if err := json.Unmarshal([]byte(out), &st); err != nil || !strings.Contains(out, `"credentials":`) || strings.Contains(out, `"github"`) {
		t.Fatalf("auth status --json: %v\n%s", err, out)
	}
	audit, err := os.ReadFile(filepath.Join(w.root, "var", "log", "abox", "admin.jsonl"))
	if err != nil || strings.Count(string(audit), "\n") != 2 || !strings.Contains(string(audit), `"op":"provider.logout"`) {
		t.Errorf("the audit trail: %v\n%s", err, audit)
	}
	w.swept(outs...)
}

// modelBox: a box whose harness's catalog answers (the stub's fixtures) and whose admin has a default model.
func modelBox(t *testing.T) *world2 {
	t.Helper()
	w := newBox(t)
	w.withState()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(repo, "tests", "stubs", "opencode")
	home := filepath.Join(w.root, "home", "tester")
	vars := map[string]string{"ABOX_ADMIN_USER": "tester", "OPENCODE_BIN_PATH": stub, "TMPDIR": t.TempDir(), "ABOX_SRC": repo}
	getenv := w.h.Env.Getenv
	w.h.Env.Getenv = func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		return getenv(k)
	}
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	w.h.Runner.CatalogServes(stub, "opencode")
	for op, file := range map[string]string{"integration.list": "integration-list.json", "provider.list": "provider-list.json",
		"model.list": "model-list.json"} {
		data, err := os.ReadFile(filepath.Join(repo, "tests", "fixtures", "opencode", file))
		if err != nil {
			t.Fatal(err)
		}
		w.h.Runner.On(stub, "api", op).Prints(string(data))
	}
	if err := os.MkdirAll(filepath.Join(home, ".abox"), 0o700); err != nil {
		t.Fatal(err)
	}
	admin := `{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {}, "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}` + "\n"
	w.write(filepath.Join("home", "tester", ".abox", "config.json"), admin)
	// the box runs OpenCode: its deployed configuration names it (with no harness the catalog has none)
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	data, err := os.ReadFile(deployed)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := box.EditConfig(doc).EnsureExtension("opencode", box.NewObject()); !ok {
		t.Fatal("the deployed configuration takes no harness")
	}
	if err := os.WriteFile(deployed, box.Format(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestModelSetAnswersJSON(t *testing.T) {
	w := modelBox(t)
	code, out, errOut := w.run("model", "set", "small", "deepseek/deepseek-flash", "--no-test", "--json",
		"--secret-file", w.write("k.env", "provider_deepseek="+fixtureKey+"\n"))
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	// the digest covers the opencode extension's tree, which changes with it
	masked := regexp.MustCompile(`"digest":"[0-9a-f]{64}"`).ReplaceAllString(out, `"digest":"<DIGEST>"`)
	clitest.Golden(t, "model-set-small.json", strings.ReplaceAll(masked, w.root, "<ROOT>"))
	// the model's check is said once (the apply's SetModel says it)
	if strings.Count(errOut, "extensions.opencode.models.small = deepseek/deepseek-flash") != 1 || strings.Count(errOut, "no model is configured") != 1 ||
		strings.Count(errOut, "deepseek/deepseek-flash: $0.15 in / $0.6 out per 1M tokens") != 1 {
		t.Errorf("the verb's lines: %q", errOut)
	}
	w.swept(out, errOut)
}
