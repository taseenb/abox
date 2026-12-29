package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func claudeSpec(key *box.CredentialPair) TUISpec {
	return TUISpec{ID: "claude-code", Dev: dev, AgentsHome: "/home/abox-agent", AdminHome: "/home/abox",
		Wrapper: "/opt/abox/extensions/claude-code/bin/claude-tui-wrapper", Environ: spec("").Environ,
		Bind: "/etc/abox/claude-code/session:/etc/claude-code", Key: key}
}

// claudeAt: Claude Code's manifest's cost.home_json.at.
var claudeAt = []string{"projects", "{folder}", "lastCost"}

var claudeTerm = Term{Term: "xterm-256color", ColorTerm: "truecolor", Lang: "en_GB.UTF-8"}

// The TUI binds the session policy's folder onto /etc/claude-code, runs in the folder, loads the sealed key only when
// the box has one, and never carries a key in its argv.
func TestClaudeTUIBindsTheSessionPolicyAndLoadsTheKeyOnlyWhenSealed(t *testing.T) {
	key := &box.CredentialPair{Name: "provider_anthropic", File: "/etc/credstore.encrypted/abox-provider-anthropic.cred"}
	for name, k := range map[string]*box.CredentialPair{"claude-key.argv": key, "claude-signin.argv": nil} {
		c := TUI(nil, claudeSpec(k), "/home/abox-dev/work/web", []string{"-c"}, claudeTerm)
		golden(t, name, argvText(c.Name, c.Args))
		text := strings.Join(c.Args, "\n")
		if !strings.Contains(text, "BindReadOnlyPaths=/etc/abox/claude-code/session:/etc/claude-code\n") ||
			!strings.Contains(text, "--working-directory=/home/abox-dev/work/web\n") {
			t.Errorf("%s: no bind of the session folder or no working folder", name)
		}
		if strings.Contains(text, "ANTHROPIC") {
			t.Errorf("%s: a key's variable is in the argv", name)
		}
		if got := strings.Contains(text, "LoadCredentialEncrypted="); got != (k != nil) {
			t.Errorf("%s: LoadCredentialEncrypted= present %v, want %v", name, got, k != nil)
		}
		if tail := c.Args[len(c.Args)-2:]; tail[0] != claudeSpec(nil).Wrapper || tail[1] != "-c" {
			t.Errorf("%s: the argv ends %q, want the wrapper and the person's args (no folder)", name, tail)
		}
	}
}

func claudeHome(t *testing.T) (*sys.Home, box.DevAccount) {
	t.Helper()
	dir := t.TempDir()
	h, err := sys.OpenHome(dir, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h, box.DevAccount{User: "abox-dev", Group: "abox-dev", Home: dir}
}

func TestClaudeCostIsTheFoldersLastCost(t *testing.T) {
	const folder = "/home/abox-dev/work/web"
	h, d := claudeHome(t)
	state := filepath.Join(d.Home, ".claude.json")
	check := func(what string, signedIn bool, wantUSD float64, wantKnown bool, wantNote string) {
		t.Helper()
		usd, known, note := HomeCost(h, d, ".claude.json", claudeAt, folder, signedIn)
		if usd != wantUSD || known != wantKnown || note != wantNote {
			t.Errorf("%s: got (%v, %v, %q), want (%v, %v, %q)", what, usd, known, note, wantUSD, wantKnown, wantNote)
		}
	}
	write := func(body string) {
		t.Helper()
		_ = os.Remove(state)
		if err := os.WriteFile(state, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check("the file absent", false, 0, false, CostNotReported)
	write(`{"projects":{"/home/abox-dev/work/other":{"lastCost":1.5}}}`)
	check("the project absent", false, 0, false, CostNotReported)
	write(`{"projects":{"/home/abox-dev/work/web":{"lastCost":"0.42"},"/x":{"lastCost":true}}}`)
	check("not a number", false, 0, false, CostNotReported)
	write(`{"projects":{"/home/abox-dev/work/web":{"lastCost":0.42},"/x":{"lastCost":"odd"}}}`)
	check("a number", false, 0.42, true, "")
	check("a subscription", true, 0, false, CostSubscription)
	write(`{"projects":{"/home/abox-dev/work/web":{"lastCost":7}},"pad":"` + strings.Repeat("a", HomeJSONMax) + `"}`)
	check("past the size cap", false, 0, false, CostNotReported)
	// a link the person planted is not followed, even to a file that holds a cost
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"projects":{"/home/abox-dev/work/web":{"lastCost":9}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(state)
	if err := os.Symlink(target, state); err != nil {
		t.Fatal(err)
	}
	check("a link", false, 0, false, CostNotReported)
}
