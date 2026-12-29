package secretcmd

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// A secret's value is in no file, command line or output: only systemd-creds reads it, on stdin.
func TestG7ASecretsValueIsOnlyEverSealed(t *testing.T) {
	w := newWorld(t)
	cfg := clitest.Replayed(t, "box-apply", "apply/snap-repo-added", "config.json")
	if err := os.WriteFile(w.path("etc/abox/config.json"), []byte(strings.ReplaceAll(cfg, "<ROOT>", w.root)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"env", "rsync", "chmod", "chown"} {
		w.h.Runner.On(cmd)
	}
	// the harness's render (opencode's) writes abox's plugin; its smoke passes
	w.h.Runner.RealRender()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"home/abox-agent/.config/systemd/user", "opt/abox/opencode"} {
		if err := os.MkdirAll(w.path(dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	base := w.h.Env.Getenv
	extra := map[string]string{"ABOX_UID_NUM": "1001", "ABOX_AGENT_UID_NUM": "1002", "PATH": os.Getenv("PATH"), "ABOX_SRC": repo}
	w.h.Env.Getenv = func(k string) string {
		if v, ok := extra[k]; ok {
			return v
		}
		return base(k)
	}
	const plain = "staging-sandbox-7731"
	for _, step := range []struct{ stdin, name, flag string }{{stripeValue, "STRIPE_SECRET_KEY", ""}, {plain, "APP_MODE", "--plain"}} {
		args := []string{"secret", "set", "o/r", step.name}
		if step.flag != "" {
			args = append(args, step.flag)
		}
		if code, _, errOut := w.run(step.stdin, args...); code != 0 {
			t.Fatalf("%v: exit %d %s", args, code, errOut)
		}
	}
	if w.sealed[box.RepoSecretCredential("o/r", "STRIPE_SECRET_KEY")] != stripeValue {
		t.Fatal("the value was not sealed")
	}

	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := apply.New(context.Background(), w.h.Env.Session, p, false)
	b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	for name, step := range map[string]func() error{
		"agent units":   b.InstallAgentUnits,
		"harness files": func() error { return b.ConvergeHarnessFiles(p.ConfigDeployed) },
	} {
		if err := step(); err != nil {
			t.Fatalf("%s: %v %s", name, err, w.h.Err.String())
		}
	}

	placeholder := ""
	for _, r := range w.records() {
		if r.Name == "STRIPE_SECRET_KEY" {
			placeholder = r.Placeholder
		}
	}
	env := w.read("etc/abox/repo-env/o__r.env")
	if placeholder == "" || !strings.Contains(env, "STRIPE_SECRET_KEY="+placeholder+"\n") || !strings.Contains(env, "APP_MODE="+plain+"\n") {
		t.Fatalf("the env file:\n%s", env)
	}
	if !strings.Contains(w.read("etc/abox/opencode/plugins/abox-repo-env.js"), `"`+w.path("etc/abox/repo-env")+`"`) {
		t.Error("abox's plugin does not name the env files")
	}
	for _, unit := range []string{"abox-agentd.service", box.SecretsProxyUnit} {
		if _, err := os.Stat(w.path("etc/systemd/system/" + unit)); err != nil {
			t.Errorf("%s was not rendered: %v", unit, err)
		}
	}

	w.nowhere(stripeValue)
	_ = filepath.WalkDir(w.root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && path != w.path("etc/abox/repo-env/o__r.env") {
			if data, _ := os.ReadFile(path); strings.Contains(string(data), plain) {
				t.Errorf("the plain value is in %s", path)
			}
		}
		return nil
	})
}
