package remote

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func muxRig(t *testing.T, extra ...string) *rig {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	vars := map[string]string{"ABOX_SSH_MUX": "1", "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"}
	for i := 0; i+1 < len(extra); i += 2 {
		vars[extra[i]] = extra[i+1]
	}
	return newRig(vars)
}

func controlOptions(args []string) []string {
	var found []string
	for i, a := range args {
		if a == "-o" && i+1 < len(args) && strings.HasPrefix(args[i+1], "Control") {
			found = append(found, args[i+1])
		}
	}
	return found
}

func TestCommandsToABoxShareOneConnection(t *testing.T) {
	r := muxRig(t)
	r.runner.OnCmd(anySSH).Prints("ok\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatal(err)
	}
	dir, sock := MuxPath(r.sess.Getenv, prod)
	want := sshHead + "-o ControlMaster=auto -o ControlPersist=60 -o ControlPath=" + sock + " -T -- admin@box.example.com abox status"
	if got := r.runner.Calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("got  %v\nwant %s", got, want)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("the directory of the control socket: %v %v", info, err)
	}
	if !strings.HasSuffix(sock, ".mux") || len(sock) > controlPathLimit {
		t.Fatalf("the control path %q (%d bytes) must end in .mux and fit the limit %d", sock, len(sock), controlPathLimit)
	}
}

func TestSharingCanBeSwitchedOff(t *testing.T) {
	r := muxRig(t, "ABOX_SSH_MUX", "0")
	r.runner.OnCmd(anySSH)
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls(); len(got) != 1 || got[0] != sshHead+"-T -- admin@box.example.com abox status" {
		t.Fatalf("ABOX_SSH_MUX=0 must send the plain connection options: %v", got)
	}
	dir, _ := MuxPath(r.sess.Getenv, prod)
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("with sharing off nothing needs a directory")
	}
}

// Sharing is the default; only an explicit 0 turns it off, so a stray empty variable cannot cost a handshake.
func TestSharingIsOnUnlessTheVariableIsZero(t *testing.T) {
	for value, want := range map[string]bool{"": true, "1": true, "yes": true, "0": false} {
		getenv := func(k string) string {
			if k == "ABOX_SSH_MUX" {
				return value
			}
			return ""
		}
		if got := muxEnabled(getenv); got != want {
			t.Errorf("ABOX_SSH_MUX=%q: enabled is %v, want %v", value, got, want)
		}
	}
}

func TestThePasswordPathIsOneConnection(t *testing.T) {
	r := muxRig(t)
	r.prompt.Answers = []string{"pw"}
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword)
	r.runner.OnCmd(isRemote(`sudo -S -p "" -v`)).Exits(0)
	r.runner.OnCmd(isRemote(`sudo -n -- abox`)).Prints("paused\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 3 {
		t.Fatalf("attempt, verification, run: %v", r.runner.Calls())
	}
	first := controlOptions(calls[0].Cmd.Args)
	if len(first) != 3 {
		t.Fatalf("no sharing options: %v", first)
	}
	for i, c := range calls {
		if got := controlOptions(c.Cmd.Args); strings.Join(got, "|") != strings.Join(first, "|") {
			t.Errorf("call %d (%s) is not on the same connection: %v, want %v", i, remoteOf(c), got, first)
		}
	}
	if calls[1].Stdin != "pw\n" || calls[2].Stdin != "pw\n" || calls[0].Stdin != "" {
		t.Fatalf("stdin: %q %q %q", calls[0].Stdin, calls[1].Stdin, calls[2].Stdin)
	}
}

func TestDataStillFollowsAProbeOnTheSharedConnection(t *testing.T) {
	r := muxRig(t)
	r.runner.OnCmd(isRemote(`exit 97`)).Exits(0).Once()
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Prints("{}\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Args: []string{"--from", "-"}, Mode: ModeDecode, Root: true, Stdin: strings.NewReader("TAR")}); err != nil {
		t.Fatal(err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 2 || calls[0].Stdin != "" || calls[1].Stdin != "TAR" {
		t.Fatalf("the probe goes first and carries no data: %v", r.runner.Calls())
	}
	if a, b := controlOptions(calls[0].Cmd.Args), controlOptions(calls[1].Cmd.Args); len(a) != 3 || strings.Join(a, "|") != strings.Join(b, "|") {
		t.Fatalf("probe %v, run %v", a, b)
	}
}

// The connection is the destination's: a re-registered name must never find the old host's master.
func TestTheConnectionBelongsToTheDestinationNotTheName(t *testing.T) {
	getenv := func(k string) string {
		return map[string]string{"XDG_RUNTIME_DIR": "/tmp", "HOME": "/home/t", "USER": "t"}[k]
	}
	pathOf := func(name, dest string) string { _, sock := MuxPath(getenv, Box{Name: name, Dest: dest}); return sock }
	base := pathOf("prod", "admin@a.example.com")
	for label, other := range map[string]string{
		"another host": pathOf("prod", "admin@b.example.com"),
		"another user": pathOf("prod", "root@a.example.com"),
		"another port": pathOf("prod", "admin@a.example.com:2222"),
		"no user":      pathOf("prod", "a.example.com"),
	} {
		if other == base {
			t.Errorf("%s shares the connection of admin@a.example.com: a command meant for one would go to the other", label)
		}
	}
	for label, same := range map[string]string{
		"asked again":            pathOf("prod", "admin@a.example.com"),
		"another name, same box": pathOf("stage", "admin@a.example.com"),
		"the ssh:// form":        pathOf("prod", "ssh://admin@a.example.com"),
	} {
		if same != base {
			t.Errorf("%s: %s != %s", label, same, base)
		}
	}
	if pathOf("prod", "ssh://admin@a.example.com:2222") != pathOf("x", "admin@a.example.com:2222") {
		t.Error("the ssh:// form of a destination with a port is the same destination")
	}
}

type noDirFS struct{ sys.FS }

func (noDirFS) EnsureDir(string, fs.FileMode) error { return errors.New("not yours") }

func TestADirectoryThatCannotBeSecuredCostsTheSharingNotTheCommand(t *testing.T) {
	r := muxRig(t)
	r.sess.FS = noDirFS{r.sess.FS}
	r.runner.OnCmd(anySSH).Prints("ok\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls(); len(got) != 1 || got[0] != sshHead+"-T -- admin@box.example.com abox status" {
		t.Fatalf("the plain connection options, with no ControlPath into a directory that is not ours: %v", got)
	}
}

func controlBases() []map[string]string {
	long := "/var/folders/zz/" + strings.Repeat("abcdefghij", 8) + "/T"
	return []map[string]string{
		{"XDG_RUNTIME_DIR": "/run/user/1000"},
		{"TMPDIR": "/var/folders/ab/cdefghijklmnopqrstuvwxyz012345/T/"},
		{"TMPDIR": "/var/folders/zz/" + strings.Repeat("a", 43) + "/T"},
		{"TMPDIR": long},
		{"XDG_RUNTIME_DIR": long, "TMPDIR": long},
		{},
	}
}

// The control path leaves room for ssh's .<16 random> suffix below the socket path limit: 86 bytes works, 87 not.
func TestTheControlPathAlwaysFits(t *testing.T) {
	names := []string{"a", "prod", strings.Repeat("x", 32)}
	dests := []string{"h", "admin@box.example.com", "someone@" + strings.Repeat("h", 60) + ".example.com:65535"}
	for _, env := range controlBases() {
		for _, n := range names {
			for _, d := range dests {
				env := env
				getenv := func(k string) string { return env[k] }
				_, shared := MuxPath(getenv, Box{Name: n, Dest: d})
				_, detached := SocketPath(getenv, n)
				for what, sock := range map[string]string{"shared": shared, "detached": detached} {
					if len(sock) > controlPathLimit {
						t.Errorf("%v %s %s: the %s path %q is %d bytes, the limit is %d", env, n, d, what, sock, len(sock), controlPathLimit)
					}
					if !filepath.IsAbs(sock) {
						t.Errorf("%q is not absolute", sock)
					}
				}
			}
		}
	}
	if got := controlPathLimit + len(".0123456789abcdef"); got > 103 {
		t.Fatalf("the limit leaves no room for ssh's temporary suffix: %d", got)
	}
}

func TestTunnelsDoNotRideTheSharedConnection(t *testing.T) {
	dest := Dest{Target: "admin@box.example.com"}
	for name, args := range map[string][]string{
		"foreground": tunnelArgs(dest, Ports{Local: 49382, Box: 49381}),
		"detached":   detachArgs(dest, Ports{Local: 49382, Box: 49381}, "/tmp/abox-x/y.sock", "/tmp/abox-x/y.sock.log"),
	} {
		if got := controlOptions(args); len(got) != 0 {
			t.Errorf("the %s tunnel carries %v", name, got)
		}
	}
}

func TestSocketPathsOfTheDetachedTunnelAndTheSharedConnectionDiffer(t *testing.T) {
	getenv := func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": "/tmp"}[k] }
	_, detached := SocketPath(getenv, "prod")
	_, shared := MuxPath(getenv, prod)
	if detached == shared || strings.HasSuffix(detached, ".mux") || !strings.HasSuffix(shared, ".mux") {
		t.Fatalf("detached %s, shared %s", detached, shared)
	}
}

func TestDisconnectEndsTheSharedConnection(t *testing.T) {
	r := muxRig(t)
	r.runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && slices.Contains(c.Args, "check") }).Complains("Master running (pid=4242)\r\n")
	r.runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && slices.Contains(c.Args, "exit") }).Complains("Exit request sent.\r\n")
	closed, err := Disconnect(context.Background(), r.sess, prod)
	if err != nil || !closed {
		t.Fatalf("%v %v", closed, err)
	}
	_, sock := MuxPath(r.sess.Getenv, prod)
	calls := r.runner.Calls()
	if len(calls) != 2 || calls[0] != "ssh -S "+sock+" -O check -- admin@box.example.com" || calls[1] != "ssh -S "+sock+" -O exit -- admin@box.example.com" {
		t.Fatalf("%v", calls)
	}
}

func TestDisconnectWithNothingOpenSaysSo(t *testing.T) {
	r := muxRig(t)
	r.runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && slices.Contains(c.Args, "check") }).Exits(255).Complains("Control socket connect(x): No such file or directory\r\n")
	closed, err := Disconnect(context.Background(), r.sess, prod)
	if err != nil || closed {
		t.Fatalf("%v %v", closed, err)
	}
	if got := r.runner.Calls(); len(got) != 1 {
		t.Fatalf("no master, so no request to end it: %v", got)
	}
}

func TestAStaleSharedConnectionIsExplained(t *testing.T) {
	r := muxRig(t)
	r.runner.OnCmd(anySSH).Exits(255).Complains("mux_client_request_session: read from master failed: Broken pipe\r\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough})
	if err == nil || !strings.Contains(err.Error(), "abox -b prod disconnect") || !strings.Contains(err.Error(), "ABOX_SSH_MUX=0") {
		t.Fatalf("%v", err)
	}
	r = muxRig(t, "ABOX_SSH_MUX", "0")
	r.runner.OnCmd(anySSH).Exits(255).Complains("mux_client_request_session: read from master failed: Broken pipe\r\n")
	_, err = r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough})
	if err == nil || strings.Contains(err.Error(), "disconnect") {
		t.Fatalf("%v", err)
	}
}
