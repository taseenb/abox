package hostcall

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

type recordingRunner struct{ got []sys.Cmd }

func (r *recordingRunner) Run(_ context.Context, c sys.Cmd) (sys.Result, error) {
	r.got = append(r.got, c)
	return sys.Result{Stdout: []byte(`{"result":1}`)}, nil
}

func (r *recordingRunner) Start(context.Context, sys.Cmd) (sys.Process, error) {
	return nil, os.ErrInvalid
}

func exportCmd() sys.Cmd {
	return sys.Cmd{Name: "/opt/abox/node/current/bin/node", Args: []string{"/opt/abox/runner/src/extmain.ts", "export", "render", "$HOME"},
		Dir: "/opt/abox/extensions/opencode", Env: []string{"PATH=/usr/bin", "TMPDIR=/root/tmp", "X=1"}, EmptyEnv: true,
		Stdin: strings.NewReader("{}"), Timeout: 30 * time.Second}
}

func TestANonRootCallRunsDirect(t *testing.T) {
	r := &recordingRunner{}
	cmd := exportCmd()
	if _, err := (Sandboxed{Runner: r, Euid: func() int { return 1000 }}).Exec(context.Background(), call("{}"), cmd); err != nil {
		t.Fatal(err)
	}
	if len(r.got) != 1 || r.got[0].Name != cmd.Name {
		t.Errorf("ran %v", r.got)
	}
}

func TestARootCallRunsInATransientUnit(t *testing.T) {
	r := &recordingRunner{}
	cmd := exportCmd()
	if _, err := (Sandboxed{Runner: r, Euid: func() int { return 0 }}).Exec(context.Background(), Call{Ext: "opencode", Export: "render"}, cmd); err != nil {
		t.Fatal(err)
	}
	if len(r.got) != 1 {
		t.Fatalf("ran %d", len(r.got))
	}
	got := r.got[0]
	if got.Name != "systemd-run" || got.Stdin != cmd.Stdin || got.Timeout <= cmd.Timeout {
		t.Errorf("the command: %+v", got)
	}
	args := strings.Join(got.Args, "\n")
	for _, want := range []string{"--wait", "--pipe", "--property=DynamicUser=yes", "--property=ProtectSystem=strict",
		"--property=PrivateNetwork=yes", "--property=NoNewPrivileges=yes", "--property=RuntimeMaxSec=30",
		"--property=WorkingDirectory=/opt/abox/extensions/opencode", "--setenv=TMPDIR=/tmp", "--setenv=X=1",
		"--property=SystemCallFilter=@system-service"} {
		if !slices.Contains(got.Args, want) {
			t.Errorf("missing %s in\n%s", want, args)
		}
	}
	if !strings.Contains(args, "--unit=abox-call-opencode_render-") || strings.Contains(args, "TMPDIR=/root/tmp") ||
		strings.Contains(args, "IPAddressAllow") {
		t.Errorf("the unit:\n%s", args)
	}
	// the command last, $ doubled for systemd
	tail := got.Args[len(got.Args)-5:]
	if tail[0] != cmd.Name || tail[4] != "$$HOME" {
		t.Errorf("the exec: %v", tail)
	}
}

// As root on a systemd box: the sandboxed call answers on stdout, cannot write the tree and reaches no network.
func TestTheSandboxHoldsAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("needs systemd")
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		t.Skip("needs systemd-run")
	}
	tree, err := os.MkdirTemp("/opt", "abox-hostcall-test.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tree) })
	if err := os.Chmod(tree, 0o777); err != nil { // writable by anyone: only the sandbox may stop the write
		t.Fatal(err)
	}
	script := `cat; touch "$1/written" 2>/dev/null && echo " wrote"; (exec 3<>/dev/tcp/1.1.1.1/53) 2>/dev/null && echo " net"; true`
	var out bytes.Buffer
	cmd := sys.Cmd{Name: "/bin/bash", Args: []string{"-c", script, "x", tree}, Dir: tree, Env: []string{"PATH=/usr/bin:/bin"},
		EmptyEnv: true, Stdin: strings.NewReader("answer"), Stdout: &out, Timeout: 20 * time.Second}
	res, err := (Sandboxed{Runner: sys.OSRunner{}}).Exec(context.Background(), Call{Ext: "test", Export: "probe"}, cmd)
	if err != nil || !res.OK() {
		t.Fatalf("%v %+v", err, res)
	}
	got := out.String() + string(res.Stdout)
	if got != "answer" {
		t.Errorf("the answer %q (want only the request echoed back)", got)
	}
	if _, err := os.Stat(filepath.Join(tree, "written")); err == nil {
		t.Error("the call wrote into the tree")
	}
}

// The call's unit is at least as strict as a hook's: homes, credstores and state hidden, other processes invisible,
// memory and tasks bounded; both trees bound back read-only.
func TestARootCallHidesWhatAHookHides(t *testing.T) {
	r := &recordingRunner{}
	p := box.Paths{Root: "", Etc: "/etc/abox", StateDir: "/var/lib/abox", LogDir: "/var/log/abox",
		Credstore: "/etc/credstore.encrypted", Tree: "/opt/abox"}
	sb := func() ext.CallSandbox {
		return ext.CallSandbox{P: p, Trees: []string{"/var/lib/abox/staging", "/opt/abox"}, Homes: []string{"/srv/abox", "/srv/agents"}}
	}
	if _, err := (Sandboxed{Runner: r, Euid: func() int { return 0 }, Sandbox: sb}).Exec(context.Background(), call("{}"), exportCmd()); err != nil {
		t.Fatal(err)
	}
	props := map[string]string{}
	for _, a := range r.got[0].Args {
		if k, v, ok := strings.Cut(strings.TrimPrefix(a, "--property="), "="); ok && strings.HasPrefix(a, "--property=") {
			props[k] = v
		}
	}
	for key, wants := range map[string][]string{
		"ProtectProc":         {"invisible"},
		"TemporaryFileSystem": {"/run:ro", "/etc/abox:ro", "/var/lib:ro", "/var/backups:ro", "/var/log/abox:ro"},
		"BindReadOnlyPaths":   {"-/var/lib/abox/staging", "-/opt/abox"},
		"InaccessiblePaths":   {"-/etc/credstore.encrypted", "-/etc/credstore", "-/etc/shadow", "-/srv/abox", "-/srv/agents"},
		"MemoryMax":           {ext.CallMemoryMax},
		"TasksMax":            {ext.CallTasksMax},
	} {
		for _, w := range wants {
			if !slices.Contains(strings.Fields(props[key]), w) {
				t.Errorf("%s=%q lacks %s", key, props[key], w)
			}
		}
	}
	if _, ok := props["PrivatePIDs"]; ok {
		t.Error("PrivatePIDs= on a dynamic account fails the start")
	}
}

// Only the online model list has the network: no loopback but its server's, the resolver bound in.
func TestOnlyANetworkCallReachesTheNetwork(t *testing.T) {
	for _, network := range []bool{false, true} {
		r := &recordingRunner{}
		c := Call{Ext: "opencode", Export: "models", Network: network}
		if _, err := (Sandboxed{Runner: r, Euid: func() int { return 0 }}).Exec(context.Background(), c, exportCmd()); err != nil {
			t.Fatal(err)
		}
		args := r.got[0].Args
		private := slices.Contains(args, "--property=PrivateNetwork=yes")
		loopback := slices.Contains(args, "--setenv="+ext.CallLoopbackEnv+"="+ext.CallLoopback)
		allow := strings.Contains(strings.Join(args, "\n"), "IPAddressAllow="+ext.CallLoopback)
		deny := strings.Contains(strings.Join(args, "\n"), "IPAddressDeny=127.0.0.0/8")
		if private == network || loopback != network || allow != network || deny != network {
			t.Errorf("network %v: private %v loopback %v allow %v deny %v", network, private, loopback, allow, deny)
		}
	}
}

// The online and offline answers are kept apart.
func TestTheNetworkIsInTheDigest(t *testing.T) {
	h, _ := testHost(t, &countingExec{}, "")
	off, on := call("{}"), call("{}")
	on.Network = true
	if h.digest(off) == h.digest(on) {
		t.Error("one digest for both")
	}
}

// A networked call is denied the box's own addresses; 127.0.0.2, its server's, stays allowed.
func TestANetworkCallIsDeniedTheBoxsOwnAddresses(t *testing.T) {
	r := &recordingRunner{}
	c := Call{Ext: "opencode", Export: "models", Network: true}
	own := func() []string { return []string{"192.0.2.4/32", "fd00::4/128"} }
	lan := strings.Join(box.LANRanges, " ")
	box := func() ext.CallSandbox {
		return ext.CallSandbox{Resolvers: []string{"192.0.2.1", "192.0.2.4", "fd00::4"}}
	}
	if _, err := (Sandboxed{Runner: r, Euid: func() int { return 0 }, Own: own, Sandbox: box}).Exec(context.Background(), c, exportCmd()); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(r.got[0].Args, "\n")
	if !strings.Contains(all, "ff00::/8 "+lan+" 192.0.2.4/32 fd00::4/128\n") {
		t.Errorf("own addresses not denied:\n%s", all)
	}
	// the router's name server is open; one that is the box itself is not
	if !strings.Contains(all, "IPAddressAllow=192.0.2.1 "+ext.CallLoopback+"\n") {
		t.Errorf("the name servers:\n%s", all)
	}
	r = &recordingRunner{}
	c.Network = false
	_, _ = (Sandboxed{Runner: r, Euid: func() int { return 0 }, Own: own}).Exec(context.Background(), c, exportCmd())
	if strings.Contains(strings.Join(r.got[0].Args, "\n"), "192.0.2.4") {
		t.Error("an offline call names the addresses")
	}
}

func TestTheBoxsOwnAddressesLeaveOutLoopbackAndLinkLocal(t *testing.T) {
	for _, a := range ownAddresses() {
		if strings.HasPrefix(a, "127.") || a == "::1/128" || strings.HasPrefix(a, "fe80:") || strings.HasPrefix(a, "169.254.") {
			t.Errorf("%s listed", a)
		}
	}
}

// The homes a root call hides by name are one list, SandboxHomes: abox's, the agents' and the instance's admin's, each
// absolute and not "/"; the install's and the upgrade's guard of a source tree reads the same list.
func TestTheCallsHiddenHomesAreOneList(t *testing.T) {
	dir := t.TempDir()
	inst := filepath.Join(dir, "instance.json")
	data, err := json.Marshal(box.Instance{Schema: box.InstanceSchema, SchemaVersion: 1, Admin: box.InstanceAdmin{Name: "adm", Home: "/srv/admin"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inst, data, 0o600); err != nil {
		t.Fatal(err)
	}
	p := box.Paths{Etc: "/etc/abox", User: "abox", Home: "/srv/abox", Instance: inst}
	getenv := func(string) string { return "" }
	if got, want := SandboxHomes(p, sys.OSFS{}, getenv, nil), []string{"/srv/abox", "/home/abox-agent", "/srv/admin"}; !slices.Equal(got, want) {
		t.Errorf("the homes %q, want %q", got, want)
	}
	h := &Host{FS: sys.OSFS{}, Getenv: getenv, P: p}
	if got := h.callSandbox().Homes; !slices.Equal(got, SandboxHomes(p, sys.OSFS{}, getenv, nil)) {
		t.Errorf("the call hides %q", got)
	}
	// the box's name server on the local network goes with the call
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "resolv.conf"), []byte("nameserver 192.168.1.1\nnameserver 1.1.1.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.P.Root = root
	if got := h.callSandbox().Resolvers; !slices.Equal(got, []string{"192.168.1.1"}) {
		t.Errorf("the call's name servers %q", got)
	}
	// no instance, a home that is "/" or relative: left out
	p.Instance, p.Home = filepath.Join(dir, "none.json"), "/"
	if got, want := SandboxHomes(p, sys.OSFS{}, getenv, nil), []string{"/home/abox-agent"}; !slices.Equal(got, want) {
		t.Errorf("no instance, abox's home /: %q, want %q", got, want)
	}
}
