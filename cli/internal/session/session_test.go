package session

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

var update = flag.Bool("update", false, "rewrite this package's golden files")

var dev = box.DevAccount{User: "abox-dev", Group: "abox-dev", UID: "1003", Home: "/home/abox-dev"}

func spec(root string) ServerSpec {
	session := filepath.Join(root, "etc/abox/opencode/session")
	return ServerSpec{ID: "opencode", Name: "OpenCode", Paths: box.Paths{Root: root, Tree: "/opt/abox"}, Dev: dev,
		AgentsHome: "/home/abox-agent", AdminHome: "/home/abox", ConfigDir: filepath.Join(root, "etc/abox/opencode"),
		Reads: []string{filepath.Join(session, "opencode.jsonc"), filepath.Join(session, "AGENTS.md")},
		Env: []string{"OPENCODE_CONFIG_DIR=" + session, "OPENCODE_DB=" + dev.Home + "/.local/share/abox/opencode/opencode.db",
			"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_AUTOUPDATE=1"}, Wrapper: "/opt/abox/extensions/opencode/bin/opencode-server-wrapper",
		Binary: filepath.Join(root, "opt/abox/opencode/bin/opencode"), ProviderEnv: filepath.Join(root, "etc/abox/provider-env"),
		Credentials: []box.CredentialPair{{Name: "provider_anthropic", File: "/etc/credstore.encrypted/abox-provider-anthropic.cred"}},
		Environ:     []string{"HOME=/home/abox-dev", "USER=abox-dev", "PATH=/home/abox-dev/.local/share/mise/shims:/opt/abox/bin:/usr/bin:/bin"}}
}

// clock is a fake clock: Sleep moves it on.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time               { return c.now }
func (c *clock) Sleep(d time.Duration)        { c.now = c.now.Add(d) }
func listening(context.Context, string) error { return nil }

func deps(r sys.Runner, c *clock, dial func(context.Context, string) error) Deps {
	return Deps{FS: sys.OSFS{}, Run: r, Now: c.Now, Sleep: c.Sleep, Dial: dial, Owners: owners(1003)}
}

// state: the unit's `systemctl show` answer.
func state(active string, since int64) string {
	return "ActiveState=" + active + "\nActiveEnterTimestamp=@" + itoa(since) + "\n"
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs (go test -update rewrites it):\n--- got\n%s--- want\n%s", name, got, want)
	}
}

// argvText: the argv one argument a line, a -p or -E with its value.
func argvText(name string, args []string) string {
	var b strings.Builder
	b.WriteString(name + "\n")
	for i := 0; i < len(args); i++ {
		if (args[i] == "-p" || args[i] == "-E") && i+1 < len(args) {
			b.WriteString("  " + args[i] + " " + args[i+1] + "\n")
			i++
			continue
		}
		b.WriteString("  " + args[i] + "\n")
	}
	return b.String()
}

func TestTheServerStartsInThePersonsSandboxWithThePasswordAsACredential(t *testing.T) {
	root := t.TempDir()
	s := spec(root)
	s.Environ = append(s.Environ, "ABOX_TREE=/opt/abox") // the opener's, as sessioncmd passes it
	r := &systest.FakeRunner{}
	r.On("systemctl", "show").Prints(state("inactive", 0))
	r.On("systemd-run").Exits(0)
	srv, err := EnsureServer(context.Background(), deps(r, &clock{time.Unix(1000, 0)}, listening), s)
	if err != nil {
		t.Fatal(err)
	}
	if srv.URL != "http://127.0.0.1:49384" || srv.PasswordPath != box.DevPasswordFile(s.Paths, s.ID) {
		t.Errorf("server = %+v", srv)
	}
	var argv []string
	for _, c := range r.Recorded() {
		if c.Cmd.Name == "systemd-run" && c.Cmd.Args[0] == "--unit="+box.DevServerUnit(s.ID) {
			argv = c.Cmd.Args
		}
	}
	golden(t, "server.argv", strings.ReplaceAll(argvText("systemd-run", argv), root, "<ROOT>"))
	// the password: 0600 in a 0700 folder, 64 hex characters, in no argument
	pw, err := os.ReadFile(srv.PasswordPath)
	if err != nil || len(pw) != 64 {
		t.Fatalf("password: %d bytes, %v", len(pw), err)
	}
	for path, mode := range map[string]os.FileMode{srv.PasswordPath: 0o600, filepath.Dir(srv.PasswordPath): 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: mode %v, want %v (%v)", path, info.Mode().Perm(), mode, err)
		}
	}
	for _, c := range r.Recorded() {
		if strings.Contains(strings.Join(append([]string{c.Cmd.Name}, c.Cmd.Args...), " ")+strings.Join(c.Cmd.Env, " "), string(pw)) {
			t.Errorf("the password is in a command: %s", c.Cmd.Name)
		}
	}
}

func TestTheTUIIsTheWrapperAttachedToTheServerWithoutThePassword(t *testing.T) {
	srv := Server{URL: box.DevHarnessURL(), PasswordPath: "/run/abox/dev-opencode/password", Credential: "opencode_server_password"}
	s := TUISpec{ID: "opencode", Dev: dev, AgentsHome: "/home/abox-agent", AdminHome: "/home/abox",
		Wrapper: "/opt/abox/extensions/opencode/bin/opencode-tui-wrapper", Environ: spec("").Environ,
		FolderArg: true, Env: []string{"OPENCODE_DISABLE_AUTOUPDATE=1"}}
	c := TUI(&srv, s, "/home/abox-dev/work/web", []string{"-c"}, Term{Term: "xterm-256color", ColorTerm: "truecolor", Lang: "en_GB.UTF-8"})
	golden(t, "tui.argv", argvText(c.Name, c.Args))
	if last := c.Args[len(c.Args)-1]; last != "/home/abox-dev/work/web" {
		t.Errorf("the folder is not last: %q", last)
	}
}

func TestAPasswordMadeAgainOrANewerInputRestartsTheServer(t *testing.T) {
	root := t.TempDir()
	s := spec(root)
	for _, f := range []string{s.Reads[0], s.Reads[1], s.ProviderEnv, s.Binary} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	started := time.Now().Add(time.Hour).Unix() // after every input's modification
	run := func(since int64) []string {
		r := &systest.FakeRunner{}
		r.On("systemctl", "show").Prints(state("active", since))
		r.On("systemctl", "stop").Exits(0)
		r.On("systemd-run").Exits(0)
		if _, err := EnsureServer(context.Background(), deps(r, &clock{time.Unix(since, 0)}, listening), s); err != nil {
			t.Fatal(err)
		}
		return r.Calls()
	}
	// first: the password is made, so the running server (an older password) starts again
	if calls := strings.Join(run(started), "\n"); !strings.Contains(calls, "systemctl stop "+box.DevServerUnit("opencode")) || !strings.Contains(calls, "systemd-run") {
		t.Errorf("a new password did not restart the server:\n%s", calls)
	}
	// then: nothing newer than its start, it is left running
	if calls := strings.Join(run(started), "\n"); strings.Contains(calls, "stop") || strings.Contains(calls, "systemd-run") {
		t.Errorf("an unchanged server was restarted:\n%s", calls)
	}
	// the session folder's config, then its text, changed after its start
	for i, f := range []string{s.Reads[0], s.Reads[1]} {
		later := time.Unix(started+60*int64(i+1), 0)
		if err := os.Chtimes(f, later, later); err != nil {
			t.Fatal(err)
		}
		if calls := strings.Join(run(started+60*int64(i)), "\n"); !strings.Contains(calls, "systemctl stop "+box.DevServerUnit("opencode")) {
			t.Errorf("a newer %s did not restart the server:\n%s", filepath.Base(f), calls)
		}
	}
}

func TestTheWaitForThePortIsBounded(t *testing.T) {
	root := t.TempDir()
	r := &systest.FakeRunner{}
	r.On("systemctl", "show").Prints(state("inactive", 0))
	r.On("systemd-run").Exits(0)
	c := &clock{time.Unix(1000, 0)}
	dials := 0
	_, err := EnsureServer(context.Background(), deps(r, c, func(context.Context, string) error { dials++; return errors.New("refused") }), spec(root))
	if err == nil || !strings.Contains(err.Error(), "did not listen on 127.0.0.1:49384") ||
		!strings.HasSuffix(err.Error(), ". Run sudo abox journal --unit session to see why") {
		t.Fatalf("err = %v", err)
	}
	if waited := c.now.Sub(time.Unix(1000, 0)); waited < WaitBound || waited > WaitBound+waitStep || dials < 2 {
		t.Errorf("waited %s over %d dials", waited, dials)
	}
}

func TestAFailedStartSaysWhyWithoutThePassword(t *testing.T) {
	root := t.TempDir()
	r := &systest.FakeRunner{}
	r.On("systemctl", "show").Prints(state("inactive", 0))
	r.On("systemd-run").Complains("Failed to start transient service unit: Unit abox-dev-opencode.service already exists.").Exits(1)
	s := spec(root)
	_, err := EnsureServer(context.Background(), deps(r, &clock{time.Unix(1000, 0)}, listening), s)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v", err)
	}
	pw, _ := os.ReadFile(box.DevPasswordFile(s.Paths, s.ID))
	if len(pw) == 0 || strings.Contains(err.Error(), string(pw)) {
		t.Errorf("the password is missing or in the error")
	}
}
