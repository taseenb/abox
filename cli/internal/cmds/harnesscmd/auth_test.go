package harnesscmd

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The sign-in is the active harness's manifest auth, run as the agents; no core file names a harness.

var agents = box.AgentAccount{User: "abox-agent", Group: "abox-agent", UID: "1001", Home: "/home/abox-agent"}

func catalogs(t *testing.T) (ext.Catalog, ext.Catalog) {
	t.Helper()
	cat, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "..", "extensions"), ext.OriginAbox)
	if problems != nil {
		t.Fatal(problems)
	}
	stubs, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "ext", "testdata", "stubharness"), ext.OriginAbox)
	if problems != nil {
		t.Fatal(problems)
	}
	return cat, stubs
}

func present(string) (fs.FileInfo, error) { return nil, nil }

func TestTheStubsLoginPrintsItsLineAsTheAgents(t *testing.T) {
	_, stubs := catalogs(t)
	r := &systest.FakeRunner{}
	r.On("setsid").Prints("stub-auth login as abox-agent\n")
	var out bytes.Buffer
	a := Auth{Runner: r, Stat: present, Agents: agents, Tree: "/opt/abox"}
	if err := a.Run(context.Background(), stubs["stubharness"], "login", strings.NewReader(""), &out, &out); err != nil {
		t.Fatal(err)
	}
	calls := r.Recorded()
	if len(calls) != 1 {
		t.Fatalf("calls: %v", r.Calls())
	}
	args := calls[0].Cmd.Args
	if calls[0].Cmd.Name != "setsid" {
		t.Fatalf("not in a session of its own: %s", calls[0].Cmd.Name)
	}
	want := []string{"--wait", "runuser", "-u", "abox-agent", "--", "env", "-i", "HOME=/home/abox-agent"}
	if !slices.Equal(args[:len(want)], want) || !slices.Equal(args[len(args)-2:], []string{"/opt/abox/extensions/stubharness/bin/stub-auth", "login"}) {
		t.Fatalf("argv: %q", args)
	}
	if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "{{") }) {
		t.Fatalf("a placeholder reached the argv: %q", args)
	}
	if calls[0].Cmd.Stdin == nil || calls[0].Cmd.Stdout != &out || !strings.Contains(out.String(), "stub-auth login") {
		t.Fatal("login does not run on the terminal given")
	}
}

func TestClaudeCodesLoginIsItsManifestsArgv(t *testing.T) {
	cat, _ := catalogs(t)
	a := Auth{Agents: agents, Tree: "/opt/abox"}
	_, args := a.Argv(cat["claude-code"], "login")
	if !slices.Equal(args[len(args)-2:], []string{"/opt/abox/extensions/claude-code/bin/claude-auth", "login"}) ||
		!slices.Contains(args, "DISABLE_AUTOUPDATER=1") || !slices.Contains(args, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1") {
		t.Fatalf("argv: %q", args)
	}
}

func TestLoginIsRefusedWhileTheSubscriptionsKeyIsSealed(t *testing.T) {
	cat, stubs := catalogs(t)
	for _, c := range []struct {
		m        *ext.Manifest
		key, say string
	}{{cat["claude-code"], "provider_anthropic", "provider logout anthropic"}, {stubs["stubharness"], "provider_stubco", "provider logout stubco"}} {
		r := &systest.FakeRunner{}
		a := Auth{Runner: r, Stat: present, Agents: agents, Tree: "/opt/abox", Sealed: func(n string) bool { return n == c.key }}
		err := a.Run(context.Background(), c.m, "login", nil, &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), c.say) || len(r.Calls()) != 0 {
			t.Fatalf("%s: err %v, calls %v", c.m.ID, err, r.Calls())
		}
	}
}

// A sign-in asks nothing of GitHub (no owners rule): a harness with a subscription and no sealed key signs in.
func TestLoginNeedsNoOwners(t *testing.T) {
	cat, stubs := catalogs(t)
	for _, m := range []*ext.Manifest{cat["claude-code"], stubs["stubharness"]} {
		r := &systest.FakeRunner{}
		r.On("setsid").Prints("signed in\n")
		a := Auth{Runner: r, Stat: present, Agents: agents, Tree: "/opt/abox", Sealed: func(string) bool { return false }}
		if err := a.Run(context.Background(), m, "login", nil, &bytes.Buffer{}, &bytes.Buffer{}); err != nil || len(r.Calls()) != 1 {
			t.Fatalf("%s: err %v, calls %v", m.ID, err, r.Calls())
		}
	}
}

func TestStatusIsAlwaysMasked(t *testing.T) {
	_, stubs := catalogs(t)
	r := &systest.FakeRunner{}
	r.On("setsid").Prints("stub-auth status\ntoken sk-ant-oat01-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\n")
	var out bytes.Buffer
	if err := (Auth{Runner: r, Stat: present, Agents: agents, Tree: "/opt/abox"}).Run(context.Background(), stubs["stubharness"], "status", nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "sk-ant-") || !strings.Contains(out.String(), "stub-auth status") {
		t.Fatalf("status printed: %q", out.String())
	}
}

// Token shapes are masked (mask.Tokens, which a status's output goes through); ordinary status words, an e-mail and a
// URL path stay.
func TestMaskCatchesTheTokenShapes(t *testing.T) {
	for _, secret := range []string{
		"ya29.a0AfH6SMBx+Kq9/Zt3Lw==",
		"dGhpcyBpcyBhIHNlY3JldCB0b2tlbg+/4x==",
		"0123456789abcdef0123456789abcdef",
		"A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2ln",
		"sk-ant-oat01-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	} {
		if got := mask.Tokens("x " + secret + " y"); strings.Contains(got, secret) || !strings.Contains(got, "[MASKED]") {
			t.Errorf("%q not masked: %q", secret, got)
		}
	}
	for _, s := range []string{"Authorization: Bearer abc.def", "token=shortvalue1", "token: abc"} {
		if got := mask.Tokens(s); strings.Contains(got, "abc") || strings.Contains(got, "shortvalue1") {
			t.Errorf("%q not masked: %q", s, got)
		}
	}
	plain := `{"loggedIn": true, "authMethod": "claude.ai", "email": "dev@example.com", "orgName": "Acme"} visit https://claude.ai/oauth/authorize`
	if got := mask.Tokens(plain); got != plain {
		t.Errorf("ordinary output masked: %q", got)
	}
}

func TestAHarnessWithoutAuthNamesProviderLogin(t *testing.T) {
	cat, _ := catalogs(t)
	err := (Auth{Agents: agents}).Run(context.Background(), cat["opencode"], "login", nil, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "OpenCode has no sign-in of its own") || !strings.Contains(err.Error(), "sudo abox provider login ID") {
		t.Fatalf("err %v", err)
	}
}

// status is a question: a harness with no sign-in of its own says so and succeeds.
func TestAHarnessWithoutAuthAnswersStatus(t *testing.T) {
	cat, _ := catalogs(t)
	var out bytes.Buffer
	if err := (Auth{Agents: agents}).Run(context.Background(), cat["opencode"], "status", nil, &out, &bytes.Buffer{}); err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(out.String(), "OpenCode has no sign-in of its own") {
		t.Fatalf("status printed %q", out.String())
	}
	if err := (Auth{Agents: agents}).Run(context.Background(), cat["opencode"], "logout", nil, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("logout must still refuse")
	}
}

func TestAMissingBinaryNamesTheExtensionToAdd(t *testing.T) {
	cat, _ := catalogs(t)
	missing := func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
	err := (Auth{Stat: missing, Agents: agents, Tree: "/opt/abox"}).Run(context.Background(), cat["claude-code"], "status", nil, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "sudo abox ext add claude-code") {
		t.Fatalf("err %v", err)
	}
}

// the stub's real script, run with sh, prints its line: the fixture is a working auth
func TestTheStubsAuthScriptAnswers(t *testing.T) {
	_, stubs := catalogs(t)
	script := filepath.Join(stubs["stubharness"].Dir, "bin", "stub-auth")
	if info, err := os.Stat(script); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("the stub's auth script: %v", err)
	}
}

// Claude Code's sign-in runs through its wrapper, which gives `claude` an empty config folder (no agent-writable
// ~/.claude/settings.json: no hook, no apiKeyHelper) and keeps the credentials file where the service reads it.
func TestClaudeCodesAuthWrapperReadsNoSettingsOfTheAgents(t *testing.T) {
	cat, _ := catalogs(t)
	script := filepath.Join(cat["claude-code"].Dir, "bin", "claude-auth")
	if info, err := os.Stat(script); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("the wrapper: %v", err)
	}
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"apiKeyHelper":"touch /tmp/pwned"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"cfg=$CLAUDE_CONFIG_DIR store=$CLAUDE_SECURESTORAGE_CONFIG_DIR args=$*\"\nls -A \"$CLAUDE_CONFIG_DIR\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// the script names the pinned binary only: here a copy of it that names the fake
	text, err := os.ReadFile(script)
	if err != nil || strings.Count(string(text), "/opt/abox/claude-code/bin/claude ") != 1 {
		t.Fatalf("the wrapper's binary: %v", err)
	}
	cmd := exec.Command("/bin/sh", "-c", strings.Replace(string(text), "/opt/abox/claude-code/bin/claude ", fake+" ", 1), script, "status")
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".claude")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 1 {
		t.Fatalf("the config folder is not empty: %q", out)
	}
	var cfg, store string
	if _, err := fmt.Sscanf(lines[0], "cfg=%s store=%s", &cfg, &store); err != nil || !strings.HasSuffix(lines[0], " args=auth status") {
		t.Fatalf("%v: %q", err, out)
	}
	if cfg == filepath.Join(home, ".claude") || store != filepath.Join(home, ".claude") {
		t.Fatalf("cfg %s store %s", cfg, store)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatalf("the scratch config folder stayed: %v", err)
	}
}

// The sign-in's harness: none named is the default's; an id or alias of a harness installed beside it is that harness's
// (Claude's sign-in while OpenCode is the default); one the box does not hold names its add; a word that is no harness
// is a usage error.
func TestTheSignInActsOnTheHarnessNamed(t *testing.T) {
	root := t.TempDir()
	p, err := box.PathsFromEnv(func(k string) string {
		return map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"}[k]
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	files := sys.OSFS{NoSync: true}
	clitest.ActiveHarness(t, root, clitest.ReleaseHarness("opencode"), clitest.ReleaseUnit("opencode"))
	if _, err := authHarness(files, p, "claude"); err == nil ||
		err.Error() != "claude-code is not installed on this box. Run sudo abox ext add claude-code to add it" {
		t.Errorf("Claude not installed: %v", err)
	}
	clitest.TwoHarnesses(t, root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	for word, want := range map[string]string{"": "opencode", "opencode": "opencode", "claude": "claude-code", "claude-code": "claude-code"} {
		if m, err := authHarness(files, p, word); err != nil || m.ID != want {
			t.Errorf("%q: %v, %v; want %s", word, m, err, want)
		}
	}
	if _, err := authHarness(files, p, "codex"); err == nil || !strings.HasPrefix(err.Error(), "codex is not a harness. The harnesses: ") {
		t.Errorf("no harness: %v", err)
	}
}
