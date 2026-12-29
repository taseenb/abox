package remote

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// realSSH is a throwaway loopback sshd with `abox` and `sudo` stubs first on PATH, to try the real ssh command lines
// (control master and all). Without ssh, ssh-keygen or a usable sshd these tests skip.
type realSSH struct {
	t       *testing.T
	dir     string // short: control socket paths have a length limit
	cfg     string // the client's ssh config, with the alias "rig"
	log     string // the server's log, one "Accepted publickey" line per handshake
	stubs   string // the box's "bin" directory
	wrapper string // what ABOX_SSH is set to: ssh -F cfg
	box     Box
}

func findTool(t *testing.T, name string, extra ...string) string {
	t.Helper()
	for _, p := range extra {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("no %s on this machine", name)
	}
	return p
}

func startSSHD(t *testing.T) *realSSH {
	t.Helper()
	sshd := findTool(t, "sshd", "/usr/sbin/sshd")
	keygen := findTool(t, "ssh-keygen")
	ssh := findTool(t, "ssh")
	dir, err := os.MkdirTemp("/tmp", "abs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	r := &realSSH{t: t, dir: dir, cfg: filepath.Join(dir, "ssh_config"), log: filepath.Join(dir, "sshd.log"),
		stubs: filepath.Join(dir, "bin"), wrapper: filepath.Join(dir, "ssh"), box: Box{Name: "rig", Dest: "rig"}}
	if err := os.Mkdir(r.stubs, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hostkey", "client"} {
		if out, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, key)).CombinedOutput(); err != nil {
			t.Skipf("ssh-keygen: %v %s", err, out)
		}
	}
	pub, err := os.ReadFile(filepath.Join(dir, "client.pub"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "authorized_keys"), pub, 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	user := os.Getenv("USER")
	if user == "" {
		user = filepath.Base(os.Getenv("HOME"))
	}
	conf := fmt.Sprintf("ListenAddress 127.0.0.1\nPort %d\nHostKey %s/hostkey\nAuthorizedKeysFile %s/authorized_keys\nPidFile none\n"+
		"PasswordAuthentication no\nKbdInteractiveAuthentication no\nUsePAM no\nStrictModes no\nLogLevel VERBOSE\nMaxSessions 20\n"+
		"SetEnv PATH=%s:/usr/bin:/bin:/usr/sbin:/sbin XDG_RUNTIME_DIR=%s\n", port, dir, dir, r.stubs, dir)
	if err := os.WriteFile(filepath.Join(dir, "sshd_config"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	client := fmt.Sprintf("Host rig\n  HostName 127.0.0.1\n  Port %d\n  IdentityFile %s/client\n  IdentitiesOnly yes\n  UserKnownHostsFile %s/known_hosts\n  StrictHostKeyChecking accept-new\n  BatchMode yes\n",
		port, dir, dir)
	if user != "" {
		client += "  User " + user + "\n"
	}
	if err := os.WriteFile(r.cfg, []byte(client), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.wrapper, []byte(fmt.Sprintf("#!/bin/sh\nexec %s -F %s \"$@\"\n", ssh, r.cfg)), 0o755); err != nil {
		t.Fatal(err)
	}
	r.stub("abox", `
if [ "$1 $2" = "ext add" ] && [ "$3" = "--from" ] && [ "$4" = "-" ]; then
  cat > "`+dir+`/received"; echo "abox received a stream"; exit 0
fi
echo "abox ran: $*"`)
	// the sudoers model of sudo_shapes_test.go: a password for everything
	r.stub("sudo", "FAKE_RULES='PASSWD ALL' FAKE_STAMP='"+dir+"/sudo-stamp'\n"+strings.TrimPrefix(fakeSudo, "#!/bin/sh\n"))

	cmd := exec.Command(sshd, "-f", filepath.Join(dir, "sshd_config"), "-D", "-E", r.log)
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start sshd as this user: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	deadline := time.Now().Add(8 * time.Second)
	for {
		out, err := exec.Command(r.wrapper, "rig", "abox", "ready").CombinedOutput()
		if err == nil && strings.Contains(string(out), "abox ran: ready") {
			break
		}
		if time.Now().After(deadline) {
			logged, _ := os.ReadFile(r.log)
			t.Skipf("the throwaway sshd does not serve this user (%v %q): %s", err, out, tailOf(string(logged), 600))
		}
		time.Sleep(100 * time.Millisecond)
	}
	return r
}

func tailOf(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (r *realSSH) stub(name, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.stubs, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *realSSH) handshakes() int {
	raw, err := os.ReadFile(r.log)
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Count(string(raw), "Accepted publickey")
}

func (r *realSSH) session(prompt *systest.FakePrompter) (sys.Session, *bytes.Buffer, *bytes.Buffer) {
	var out, errs bytes.Buffer
	env := map[string]string{"ABOX_SSH": r.wrapper, "XDG_RUNTIME_DIR": r.dir, "HOME": "/home/t", "USER": "t"}
	s := sys.Session{
		In: strings.NewReader(""), Out: &out, Err: &errs, TermOut: &out, TermErr: &errs,
		Getenv: func(k string) string { return env[k] },
		FS:     sys.OSFS{NoSync: true}, Runner: sys.OSRunner{}, Prompt: prompt,
	}
	r.t.Cleanup(func() { _, _ = Disconnect(context.Background(), s, r.box) }) // no master may outlive the test
	return s, &out, &errs
}

var masterPID = regexp.MustCompile(`pid=(\d+)`)

func TestRealSSHFirstCommandDoesNotWaitForTheMasterAndTheRestShareIt(t *testing.T) {
	r := startSSHD(t)
	s, out, _ := r.session(&systest.FakePrompter{})
	x := &Executor{}
	before := r.handshakes()
	for i := 1; i <= 3; i++ {
		started := time.Now()
		if _, err := x.Exec(context.Background(), s, Request{Box: r.box, Verb: []string{"status"}, Args: []string{fmt.Sprint(i)}, Mode: ModePassthrough}); err != nil {
			t.Fatalf("command %d: %v", i, err)
		}
		// the master stays for ControlPersist (60 s): waiting for its pipes would take that long
		took := time.Since(started)
		t.Logf("command %d returned in %v", i, took.Round(time.Millisecond))
		if took > 10*time.Second {
			t.Fatalf("command %d took %v: the background master holds the command's pipes", i, took)
		}
	}
	if got := out.String(); got != "abox ran: status 1\nabox ran: status 2\nabox ran: status 3\n" {
		t.Fatalf("%q", got)
	}
	if n := r.handshakes() - before; n != 1 {
		t.Fatalf("three commands took %d logins; sharing means one", n)
	}
	closed, err := Disconnect(context.Background(), s, r.box)
	if err != nil || !closed {
		t.Fatalf("closed=%v err=%v", closed, err)
	}
	if closed, err := Disconnect(context.Background(), s, r.box); err != nil || closed {
		t.Fatalf("a second Disconnect finds nothing: closed=%v err=%v", closed, err)
	}
	if _, err := x.Exec(context.Background(), s, Request{Box: r.box, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatal(err)
	}
	if n := r.handshakes() - before; n != 2 {
		t.Fatalf("after Disconnect the next command logs in again: %d logins", n)
	}
}

func TestRealSSHSurvivesAMasterThatWasKilled(t *testing.T) {
	r := startSSHD(t)
	s, _, errs := r.session(&systest.FakePrompter{})
	x := &Executor{}
	if _, err := x.Exec(context.Background(), s, Request{Box: r.box, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatal(err)
	}
	_, sock := MuxPath(s.Getenv, r.box)
	check, err := exec.Command(r.wrapper, "-S", sock, "-O", "check", "rig").CombinedOutput()
	m := masterPID.FindStringSubmatch(string(check))
	if err != nil || m == nil {
		t.Fatalf("no master after a command: %v %s", err, check)
	}
	var pid int
	fmt.Sscan(m[1], &pid)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	before := r.handshakes()
	if _, err := x.Exec(context.Background(), s, Request{Box: r.box, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatalf("a stale control socket broke the next command: %v (%s)", err, errs.String())
	}
	if r.handshakes()-before != 1 {
		t.Fatal("the next command should have logged in once, as the new master")
	}
}

func TestRealSSHThePasswordPathIsOneLoginAndTheStreamArrivesWhole(t *testing.T) {
	r := startSSHD(t)
	prompt := &systest.FakePrompter{Answers: []string{"hunter2"}}
	s, out, errs := r.session(prompt)
	x := &Executor{}
	before := r.handshakes()

	if _, err := x.Exec(context.Background(), s, Request{Box: r.box, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if out.String() != "abox ran: pause\n" || len(prompt.Questions) != 1 {
		t.Fatalf("out %q, questions %v", out.String(), prompt.Questions)
	}

	data := make([]byte, 300_000)
	for i := range data {
		data[i] = byte(i*7 + i>>8) // not compressible by luck, and no newline pattern to hide a lost line
	}
	out.Reset()
	if _, err := x.Exec(context.Background(), s, Request{Box: r.box, Verb: []string{"ext", "add"}, Args: []string{"--from", "-"}, Mode: ModePassthrough, Root: true, Stdin: bytes.NewReader(data)}); err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	got, err := os.ReadFile(filepath.Join(r.dir, "received"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("the box received %d bytes (err %v), sent %d: the stream did not arrive whole", len(got), err, len(data))
	}
	if len(prompt.Questions) != 1 {
		t.Fatalf("the password is asked once per process: %v", prompt.Questions)
	}
	if n := r.handshakes() - before; n != 1 {
		t.Fatalf("probe, verification, two runs: %d logins, want 1", n)
	}
	for _, c := range []string{out.String(), errs.String()} {
		if strings.Contains(c, "hunter2") {
			t.Fatalf("the password was printed: %q", c)
		}
	}
}

// The tree arrives in a login-user-only directory, installs as root through sudo's password path, and is removed.
func TestRealSSHTheTreeIsStagedTheInstallerRunsFromItAndItIsCleanedUp(t *testing.T) {
	r := startSSHD(t)
	prompt := &systest.FakePrompter{Answers: []string{"hunter2"}}
	s, out, errs := r.session(prompt)
	x := &Executor{}
	ctx := context.Background()

	tree, err := PackSource(ctx, s, writeTree(t, "1.2.3", map[string]string{"web/dist/index.html": "ui\n", "runner/package.json": "{}\n"}), ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := x.Stage(ctx, s, r.box, tree)
	if err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if !validStagedDir(dir) {
		t.Fatalf("%q", dir)
	}
	for name, want := range map[string]string{"VERSION": "1.2.3\n", "web/dist/index.html": "ui\n", "runner/package.json": "{}\n"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "install.sh")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("the installer must be there and executable: %v %v", info, err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the staging directory is the user's to write, every account's to read: %v %v", info, err)
	}

	args := []string{"--admin-user", "admin", "--repos", "a/b,c/d", "--non-interactive"}
	if _, err := x.Exec(ctx, s, Request{Box: r.box, Program: []string{"bash", dir + "/install.sh"}, Args: args, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if got := out.String(); got != "installer ran: --admin-user admin --repos a/b,c/d --non-interactive\n" {
		t.Fatalf("%q", got)
	}
	if len(prompt.Questions) != 1 {
		t.Fatalf("%v", prompt.Questions)
	}

	if err := x.Unstage(ctx, s, r.box, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the staging directory is still there: %v", err)
	}
}

func TestRealSSHThePreflightDescribesTheBox(t *testing.T) {
	r := startSSHD(t)
	s, _, errs := r.session(&systest.FakePrompter{})
	p, err := (&Executor{}).Preflight(context.Background(), s, r.box)
	if err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if string(p.OS) != runtime.GOOS || p.User == "" || !p.Sudo && runtime.GOOS == "darwin" {
		t.Fatalf("%+v", p)
	}
	if runtime.GOOS == "darwin" {
		if err := p.Supported(); err == nil || !strings.Contains(err.Error(), "macOS") {
			t.Fatalf("this Mac is not a box yet, and says so: %v", err)
		}
	}
	if !p.AboxInstalled {
		t.Fatalf("the stub abox is on the server's PATH: %+v", p)
	}
}

// No terminal, password sudo: the password on stdin is checked once; a wrong one is refused in words, never silently.
func TestRealSSHWithoutATerminalSudosPasswordComesOnStandardInput(t *testing.T) {
	r := startSSHD(t)
	s, out, errs := r.session(&systest.FakePrompter{}) // no answers: there is no terminal to ask on
	s.In = strings.NewReader("hunter2\n")
	x := &Executor{}
	req := Request{Box: r.box, Program: []string{"abox"}, Args: []string{"install-like", "--non-interactive"}, Mode: ModePassthrough, Root: true}
	if _, err := x.Exec(context.Background(), s, req); err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if out.String() != "abox ran: install-like --non-interactive\n" {
		t.Fatalf("out %q", out.String())
	}
	if strings.Contains(out.String()+errs.String(), "hunter2") {
		t.Fatal("the password was printed")
	}

	_ = os.Remove(filepath.Join(r.dir, "sudo-stamp")) // sudo forgets the good password
	s, out, _ = r.session(&systest.FakePrompter{})
	s.In = strings.NewReader("wrong\n")
	_, err := (&Executor{}).Exec(context.Background(), s, req)
	if err == nil || !strings.Contains(err.Error(), "rejected the password given on standard input") || out.Len() != 0 {
		t.Fatalf("a wrong password: %v, out %q", err, out.String())
	}
	s, _, _ = r.session(&systest.FakePrompter{})
	_, err = (&Executor{}).Exec(context.Background(), s, req)
	if err == nil || !strings.Contains(err.Error(), "standard input gave none") {
		t.Fatalf("no password: %v", err)
	}
}

// An interactive verb from a client with no terminal runs without ssh -t, sudo's password on standard input.
func TestRealSSHAnInteractiveVerbWithoutATerminalTakesSudosPasswordOnStandardInput(t *testing.T) {
	r := startSSHD(t)
	s, out, errs := r.session(&systest.FakePrompter{}) // no answers: there is no terminal to ask on
	s.In = strings.NewReader("hunter2\n")
	req := Request{Box: r.box, Verb: []string{"model", "set"}, Args: []string{"default", "p/m"}, Mode: ModeInteractive, Root: true, NoTerminal: true}
	if _, err := (&Executor{}).Exec(context.Background(), s, req); err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if out.String() != "abox ran: model set default p/m\n" {
		t.Fatalf("out %q (%s)", out.String(), errs.String())
	}

	_ = os.Remove(filepath.Join(r.dir, "sudo-stamp"))
	s, out, errs = r.session(&systest.FakePrompter{})
	s.In = strings.NewReader("hunter2\n")
	secretKey := []byte("provider_p=KEY\n")
	req = Request{Box: r.box, Verb: []string{"ext", "add"}, Args: []string{"--from", "-"}, Mode: ModeInteractive, Root: true, NoTerminal: true,
		Stdin: bytes.NewReader(secretKey), StdinApart: true}
	if _, err := (&Executor{}).Exec(context.Background(), s, req); err != nil {
		t.Fatalf("a secret from a file: %v (%s)", err, errs.String())
	}
	if got, err := os.ReadFile(filepath.Join(r.dir, "received")); err != nil || !bytes.Equal(got, secretKey) {
		t.Fatalf("the box received %q (%v): the secret after the password, whole", got, err)
	}
	if strings.Contains(out.String()+errs.String(), "hunter2") {
		t.Fatal("the password was printed")
	}
}

// An interactive verb whose sudo needs a password gets it through a FIFO from a second session of the connection: the
// fake sudo stamps only when it reads the right password, and the FIFO's directory is gone after.
func TestRealSSHAnInteractiveVerbGetsSudosPasswordThroughAFIFO(t *testing.T) {
	r := startSSHD(t)
	r.stub("timeout", `shift; exec "$@"`) // macOS has none; on a box coreutils' bounds the writer
	stamp := filepath.Join(r.dir, "sudo-stamp")
	leftovers := func() []string {
		m, _ := filepath.Glob(filepath.Join(r.dir, "abox-sudo-*"))
		return m
	}
	req := Request{Box: r.box, Verb: []string{"ext", "add"}, Args: []string{"mise"}, Mode: ModeInteractive, Root: true}

	s, out, errs := r.session(&systest.FakePrompter{}) // nothing can be asked: the password is the process's
	x := &Executor{}
	x.keep(r.box, secret.FromString("hunter2"))
	if _, err := x.Exec(context.Background(), s, req); err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if !strings.Contains(out.String(), "abox ran: ext add mise") {
		t.Fatalf("out %q (%s)", out.String(), errs.String())
	}
	if _, err := os.Stat(stamp); err != nil {
		t.Fatalf("sudo never read the password from the FIFO: %v", err)
	}
	if l := leftovers(); len(l) != 0 {
		t.Fatalf("left on the box: %v", l)
	}

	_ = os.Remove(stamp)
	prompt := &systest.FakePrompter{Answers: []string{"hunter2"}}
	s, out, errs = r.session(prompt)
	x = &Executor{}
	x.keep(r.box, secret.FromString("wrong"))
	if _, err := x.Exec(context.Background(), s, req); err != nil {
		t.Fatalf("%v (%s)", err, errs.String())
	}
	if !strings.Contains(out.String(), "abox ran: ext add mise") || len(prompt.Questions) != 1 || !strings.Contains(errs.String(), "Type it again") {
		t.Fatalf("out %q, asked %v, errs %q", out.String(), prompt.Questions, errs.String())
	}
	if strings.Contains(out.String()+errs.String(), "hunter2") {
		t.Fatal("the password was printed")
	}
	if l := leftovers(); len(l) != 0 {
		t.Fatalf("left on the box: %v", l)
	}
}
