package sessioncmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

// claudeWorld: the box's harness is Claude Code; before (when not "") is the person's ~/.claude.json, and the TUI's run
// writes after (when not "") there, as Claude Code does when it exits. Both may name acme/web's folder as <folder>.
func claudeWorld(t *testing.T, before, after string) *boxWorld {
	w := newBoxWorld(t)
	w.f.Active = ClaudeCode
	folder := w.f.Dev.Work() + "/acme/web"
	before, after = strings.ReplaceAll(before, "<folder>", folder), strings.ReplaceAll(after, "<folder>", folder)
	if err := os.MkdirAll(w.f.Dev.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(w.f.Dev.Home, ".claude.json")
	if before != "" {
		if err := os.WriteFile(state, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.h.Runner.On("systemd-run").Responds(func(sys.Cmd) sys.Result {
		if after != "" {
			if err := os.WriteFile(state, []byte(after), 0o600); err != nil {
				t.Error(err)
			}
		}
		return sys.Result{}
	})
	return w
}

// Claude beside the default: with its own model, abox claude opens Claude's session while OpenCode stays the default,
// with Claude's own session folder and wrapper; the audit names Claude.
func TestAClaudeSessionBesideTheDefault(t *testing.T) {
	w := claudeWorld(t, "", "")
	w.f.Active = OpenCode
	models := box.NewObject()
	models.Set("default", "anthropic/claude-sonnet-5-5")
	claude := box.NewObject()
	claude.Set("models", models)
	w.f.Config.Extensions = []box.Named[any]{{ID: OpenCode, Value: box.NewObject()}, {ID: ClaudeCode, Value: claude}}
	if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: ClaudeCode}); err != nil {
		t.Fatal(err)
	}
	args := w.tuiArgs(t)
	for _, want := range []string{"--uid=abox-dev", "/etc/abox/claude-code/session:/etc/claude-code", "extensions/claude-code/bin/claude-tui-wrapper"} {
		if !strings.Contains(args, want) {
			t.Errorf("the TUI lacks %q: %s", want, args)
		}
	}
	if strings.Contains(args, "opencode") {
		t.Errorf("Claude's session names OpenCode: %s", args)
	}
}

func (w *boxWorld) sealAnthropic(t *testing.T) string {
	file := filepath.Join(w.p.Credstore, box.CredentialFile("provider_anthropic"))
	if err := os.MkdirAll(w.p.Credstore, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func (w *boxWorld) tuiArgs(t *testing.T) string {
	for _, call := range w.h.Runner.Recorded() {
		if call.Cmd.Name == "systemd-run" {
			return strings.Join(call.Cmd.Args, " ")
		}
	}
	t.Fatalf("no TUI: %q", w.h.Runner.Calls())
	return ""
}

func project(folder, entry string) string { return `{"projects":{"` + folder + `":` + entry + `}}` }

// With a sealed key: the key loaded as a credential (never in the argv), the session policy bound, the wrapper in the
// folder with the person's args; the cost Claude Code saved for the folder, printed and audited.
func TestAClaudeSessionWithAKey(t *testing.T) {
	w := claudeWorld(t, "", project("<folder>", `{"lastCost":1.234,"lastDuration":5}`))
	folder := w.f.Dev.Work() + "/acme/web"
	file := w.sealAnthropic(t)
	if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: ClaudeCode, Args: []string{"-c"}}); err != nil {
		t.Fatal(err)
	}
	args := w.tuiArgs(t)
	for _, want := range []string{"--pty", "--uid=abox-dev", "--working-directory=" + folder,
		"LoadCredentialEncrypted=provider_anthropic:" + file, "/etc/abox/claude-code/session:/etc/claude-code",
		"extensions/claude-code/bin/claude-tui-wrapper -c"} {
		if !strings.Contains(args, want) {
			t.Errorf("the TUI lacks %q: %s", want, args)
		}
	}
	if strings.HasSuffix(args, folder) || strings.Contains(args, "ANTHROPIC") {
		t.Errorf("the TUI's argv: %s", args)
	}
	if got := w.h.Out.String(); got != "This session cost $1.23.\nContinue with abox claude-code acme/web -c\n" {
		t.Errorf("the cost line: %q", got)
	}
	lines := w.audit(t)
	if len(lines) != 1 || lines[0].Outcome != "ok" || lines[0].Args["harness"] != ClaudeCode || lines[0].Args["cost_usd"] != 1.234 {
		t.Fatalf("the audit: %+v", lines)
	}
}

// Signed in (no sealed key): no credential loaded, the cost is the subscription's, nothing read.
func TestAClaudeSessionSignedIn(t *testing.T) {
	w := claudeWorld(t, "", "")
	if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "shop", Harness: ClaudeCode}); err != nil {
		t.Fatal(err)
	}
	if args := w.tuiArgs(t); strings.Contains(args, "LoadCredentialEncrypted") || !strings.Contains(args, "/etc/claude-code") {
		t.Errorf("the TUI's argv: %s", args)
	}
	if got := w.h.Out.String(); got != "This session's cost is covered by the subscription.\nContinue with abox claude-code shop -c\n" {
		t.Errorf("the cost line: %q", got)
	}
	if lines := w.audit(t); len(lines) != 1 || lines[0].Args["unpriced"] != true {
		t.Fatalf("the audit: %+v", lines)
	}
}

// A folder's entry the session left as it was holds an earlier session's cost: not reported. No file, no entry, or a
// value that is not a number: not reported. A changed entry: its cost.
func TestAClaudeSessionsCost(t *testing.T) {
	folder := "<folder>"
	old := `{"lastCost":0.5,"lastDuration":1}`
	for name, tc := range map[string]struct{ before, after, want string }{
		"unchanged":  {project(folder, old), "", "This session's cost was not reported."},
		"rewritten":  {project(folder, old), project(folder, old), "This session's cost was not reported."},
		"no file":    {"", "", "This session's cost was not reported."},
		"no number":  {"", project(folder, `{"lastCost":"x"}`), "This session's cost was not reported."},
		"another":    {"", project("/elsewhere", `{"lastCost":2}`), "This session's cost was not reported."},
		"changed":    {project(folder, old), project(folder, `{"lastCost":0.003,"lastDuration":2}`), "This session cost less than $0.01."},
		"first time": {"", project(folder, `{"lastCost":0.5}`), "This session cost $0.50."},
	} {
		t.Run(name, func(t *testing.T) {
			w := claudeWorld(t, tc.before, tc.after)
			w.sealAnthropic(t)
			if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: ClaudeCode}); err != nil {
				t.Fatal(err)
			}
			if got, _, _ := strings.Cut(w.h.Out.String(), "\n"); got != tc.want {
				t.Errorf("%q, want %q", got, tc.want)
			}
		})
	}
}

// The TUI's exit names the TUI the verb opens as its help does (the release table's "Claude"), never the box's own
// catalog name for the harness (here another); a harness the table lacks, by its id.
func TestTheTUIsExitNamesTheTUIAsTheHelpDoes(t *testing.T) {
	w := newBoxWorld(t)
	w.f.Active = ClaudeCode
	w.f.Cat[ClaudeCode].Name = "Acme Agent"
	if err := os.MkdirAll(w.f.Dev.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	w.h.Runner.On("systemd-run").Exits(3)
	if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: ClaudeCode}); err == nil {
		t.Fatal("the TUI's exit 3 was not the verb's")
	}
	data, _ := os.ReadFile(ops.AuditPath(w.p))
	if !strings.Contains(string(data), "Claude exited with status 3") || strings.Contains(string(data), "Acme Agent") {
		t.Errorf("the audit: %s", data)
	}
	if got := tuiName("acme-harness"); got != "acme-harness" {
		t.Errorf("a harness the release table lacks: %q", got)
	}
}
