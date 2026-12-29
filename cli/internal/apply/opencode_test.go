package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
)

func casePart(text, part string) string {
	_, rest, _ := strings.Cut(text, "--- "+part+"\n")
	if i := strings.Index(rest, "--- stderr\n"); part == "stdout" && i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// each different render keeps the previous file as FILE.bak.<UTC>; only the newest is kept
func TestRenderKeepsOneBackup(t *testing.T) {
	snap := golden(t, "apply/snap-unchanged.txt")
	w := newWorld(t, section(snap, "config.json"), "provider_deepseek")
	w.env["PATH"] = os.Getenv("PATH")
	source := filepath.Join(w.root, "admin.json")
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	clock := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	w.b.S.Now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	if err := os.MkdirAll(filepath.Join(w.root, "etc", "abox", "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		text := string(deployed)
		if i%2 == 1 {
			text = strings.Replace(text, `"default": "deepseek/deepseek-flash"`, `"default": "deepseek/deepseek-pro"`, 1)
		}
		if err := os.WriteFile(source, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := w.b.ConvergeHarnessFiles(source); err != nil {
			t.Fatalf("render %d: %v %s", i, err, w.err.String())
		}
		if i == 0 {
			got, _ := os.ReadFile(filepath.Join(ocDir(w.b), "opencode.jsonc"))
			if w.norm(string(got)) != section(snap, "opencode.jsonc") {
				t.Errorf("opencode.jsonc differs from the recording:\n%s", lineDiff(section(snap, "opencode.jsonc"), w.norm(string(got))))
			}
			env, _ := os.ReadFile(box.ProviderEnvFile(w.b.P))
			if string(env) != section(snap, "provider-env") {
				t.Errorf("provider-env %q", env)
			}
		}
	}
	backups, _ := filepath.Glob(filepath.Join(ocDir(w.b), "opencode.jsonc.bak.*"))
	if len(backups) != harnessBackups {
		t.Fatalf("%d backups: %v", len(backups), backups)
	}
	for _, gone := range []string{"20261112T100100Z", "20261112T100500Z"} {
		if _, err := os.Stat(filepath.Join(ocDir(w.b), "opencode.jsonc.bak."+gone)); err == nil {
			t.Errorf("the oldest backup %s was kept", gone)
		}
	}
	// the session folder's opencode.jsonc holds the model too: each render saves its backup after the agents' one
	if !strings.Contains(w.out.String(), "   previous managed config saved as "+filepath.Join(ocDir(w.b), "opencode.jsonc.bak.20261112T101100Z")+"\n") {
		t.Errorf("%s", w.out.String())
	}
	if info, _ := os.Stat(filepath.Join(ocDir(w.b), "opencode.jsonc")); info.Mode().Perm() != 0o444 {
		t.Errorf("mode %v", info.Mode())
	}
}

// Memory's plugin configuration from its manifest: enabled repositories' trees under optInPaths, apiUrl memory@1's name
// (routed by abox's shim); a link the agents put at ~/.hindsight stops the step, its target untouched.
func TestMemorysPluginConfigIsTheOneItsGoWrote(t *testing.T) {
	snap := golden(t, "apply/snap-repo-added.txt")
	config := withExtension(t, section(snap, "config.json"), "hindsight", "{}")
	w := newWorld(t, config)
	home := w.b.Agents().Home
	if err := os.MkdirAll(home, 0o750); err != nil {
		t.Fatal(err)
	}
	render := func(config string) error {
		t.Helper()
		if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(strings.ReplaceAll(config, "<ROOT>", w.root)), 0o644); err != nil {
			t.Fatal(err)
		}
		return w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed)
	}
	if err := render(config); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	file := filepath.Join(home, ".hindsight", "coding-agent.json")
	got, _ := os.ReadFile(file)
	want := "{\n  \"serverMode\": \"self-hosted\",\n  \"apiUrl\": \"http://127.0.0.1:8888\",\n  \"optInOnly\": true,\n  \"optInPaths\": [\n" +
		"    \"<ROOT>/home/abox-agent/workspace/o__r\"\n  ],\n  \"autoUpdate\": false,\n  \"sessionsApi\": false,\n  \"harnesses\": {\n    \"opencode\": {\n" +
		"      \"disabled\": false\n    }\n  }\n}\n"
	if w.norm(string(got)) != want {
		t.Errorf("coding-agent.json:\n%s", lineDiff(want, w.norm(string(got))))
	}
	if err := render(withExtension(t, config, "hindsight", `{"ports": {"ui": 7000, "api": 7001}}`)); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	if got, _ := os.ReadFile(file); !strings.Contains(string(got), `"apiUrl": "http://127.0.0.1:7001",`) || strings.Contains(string(got), ":7000") {
		t.Errorf("apiUrl is not the API's port on the loopback:\n%s", got)
	}
	victim := filepath.Join(w.root, "victim")
	_ = os.MkdirAll(victim, 0o755)
	_ = os.RemoveAll(filepath.Join(home, ".hindsight"))
	if err := os.Symlink(victim, filepath.Join(home, ".hindsight")); err != nil {
		t.Fatal(err)
	}
	if err := render(config); err == nil {
		t.Error("a link at ~/.hindsight was followed")
	}
	if info, _ := os.Stat(victim); info.Mode().Perm() != 0o755 {
		t.Errorf("the target's mode changed: %v", info.Mode())
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Errorf("written into the target: %v", entries)
	}
}

func TestStripJSONC(t *testing.T) {
	got := string(box.StripJSONC([]byte("// head\n{\"a\": \"x // y /* z */\", /* c */ \"b\": [1, 2,],\n}\n")))
	if got != "\n{\"a\": \"x // y /* z */\",  \"b\": [1, 2]\n}\n" {
		t.Errorf("%q", got)
	}
}

func TestJSONCCommentAfterATrailingComma(t *testing.T) {
	got := string(box.StripJSONC([]byte("{\"a\": 1, // note\n /* more */ }\n")))
	if _, err := box.ParseDoc([]byte(got)); err != nil {
		t.Errorf("%q: %v", got, err)
	}
}
