package remote

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func answer(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }

func TestThePlatformIsReadFromThePreflightAnswer(t *testing.T) {
	p, err := ParsePlatform(answer("os=Linux", "arch=aarch64", "init=systemd", "user=admin", "sudo=yes", "distro=ubuntu", "distro_version=24.04", "distro_like=debian"))
	if err != nil {
		t.Fatal(err)
	}
	want := Platform{OS: OSLinux, Distro: "ubuntu", DistroVersion: "24.04", Arch: "arm64", Init: InitSystemd, User: "admin", Sudo: true}
	if p != want {
		t.Fatalf("got  %+v\nwant %+v", p, want)
	}
	if err := p.Supported(); err != nil {
		t.Fatalf("Ubuntu with systemd on arm64 is a box: %v", err)
	}
	if p.AboxInstalled || p.AboxVersion != "" {
		t.Fatalf("no abox line, no abox: %+v", p)
	}
}

func TestAnInstalledAboxAndItsVersion(t *testing.T) {
	base := []string{"os=Linux", "arch=x86_64", "init=systemd", "user=admin", "sudo=yes", "distro=debian", "distro_version=12", "distro_like="}
	p, err := ParsePlatform(answer(append(base, "abox=1.2.3")...))
	if err != nil || !p.AboxInstalled || p.AboxVersion != "1.2.3" || p.Arch != "amd64" {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = ParsePlatform(answer(append(base, "abox=")...))
	if err != nil || !p.AboxInstalled || p.AboxVersion != "" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestOnlyUbuntuAndDebianWithSystemdAreBoxesForNow(t *testing.T) {
	line := func(os, arch, init, distro, version string) []byte {
		return answer("os="+os, "arch="+arch, "init="+init, "user=admin", "sudo=yes", "distro="+distro, "distro_version="+version, "distro_like=")
	}
	cases := []struct {
		name string
		in   []byte
		want string // a piece of the refusal; "" means supported
	}{
		{"ubuntu", line("Linux", "x86_64", "systemd", "ubuntu", "26.04"), ""},
		{"debian", line("Linux", "aarch64", "systemd", "debian", "13"), ""},
		{"a macOS machine", answer("os=Darwin", "arch=arm64", "init=launchd", "user=me", "sudo=yes"), "macOS"},
		{"another Linux", line("Linux", "x86_64", "systemd", "alpine", "3.20"), "alpine"},
		{"a derivative (the installer matches the exact id)", answer("os=Linux", "arch=x86_64", "init=systemd", "user=a", "sudo=yes", "distro=linuxmint", "distro_version=22", "distro_like=ubuntu debian"), "linuxmint"},
		{"no systemd", line("Linux", "x86_64", "other", "debian", "12"), "systemd"},
		{"another architecture", line("Linux", "riscv64", "systemd", "debian", "12"), "riscv64"},
		{"another OS", line("FreeBSD", "amd64", "other", "", ""), "freebsd"},
	}
	for _, c := range cases {
		p, err := ParsePlatform(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		err = p.Supported()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: want a refusal that says %q, got %v", c.name, c.want, err)
		}
	}
	p, _ := ParsePlatform(answer("os=Darwin", "arch=arm64", "init=launchd", "user=me", "sudo=yes"))
	if err := p.Supported(); err == nil || !strings.Contains(err.Error(), "Ubuntu or Debian") {
		t.Fatalf("%v", err)
	}
}

// What the box says reaches this terminal: control characters, forged lines and absurd lengths are not taken as is.
func TestAHostileAnswerIsNotTrusted(t *testing.T) {
	long := strings.Repeat("a", 500)
	p, err := ParsePlatform(answer("os=Linux", "arch=x86_64", "init=systemd", "user=admin", "sudo=yes", "distro=ubu\x1b[31mntu", "distro_version="+long, "init=other", "bogus=1", "no equals sign", "abox=1.0\x00"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(p.Distro, "\x1b") || p.Distro != "?" || p.DistroVersion != "?" || p.Init != InitSystemd {
		t.Fatalf("%+v", p)
	}
	if err := p.Supported(); err == nil {
		t.Fatal("a distribution this client could not read is not supported")
	}
	if strings.ContainsAny(p.AboxVersion, "\x00") || p.AboxVersion != "?" {
		t.Fatalf("%q", p.AboxVersion)
	}
}

func TestAnIncompleteAnswerIsAnError(t *testing.T) {
	for _, in := range [][]byte{nil, []byte("hello\n"), answer("os=Linux"), answer("os=Linux", "arch=x86_64", "init=systemd")} {
		if _, err := ParsePlatform(in); err == nil || !strings.Contains(err.Error(), "preflight") {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestPreflightRunsTheFixedScriptOnTheBox(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("os=Linux\narch=x86_64\ninit=systemd\nuser=admin\nsudo=yes\ndistro=ubuntu\ndistro_version=24.04\ndistro_like=debian\nabox=1.2.3\n")
	p, err := r.x.Preflight(context.Background(), r.sess, prod)
	if err != nil || p.Distro != "ubuntu" || p.AboxVersion != "1.2.3" {
		t.Fatalf("%+v %v", p, err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 1 || !strings.HasPrefix(remoteOf(calls[0]), "sh -c ") || strings.Contains(remoteOf(calls[0]), "--json") {
		t.Fatalf("%v", r.runner.Calls())
	}
	if calls[0].Stdin != "" {
		t.Fatal("the preflight sends nothing")
	}
}

func TestPreflightExplainsAnUnreachableBox(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Exits(255).Complains("ssh: Could not resolve hostname box.example.com\n")
	if _, err := r.x.Preflight(context.Background(), r.sess, prod); err == nil || !strings.Contains(err.Error(), "could not reach prod") {
		t.Fatalf("%v", err)
	}
}

func TestThePreflightScriptRunsInARealShell(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	res, err := sys.OSRunner{}.Run(context.Background(), sys.Cmd{Name: "sh", Args: []string{"-c", scriptPlatform, "sh"}})
	if err != nil || !res.OK() {
		t.Fatalf("%v %+v", err, res)
	}
	p, err := ParsePlatform(res.Stdout)
	if err != nil {
		t.Fatalf("%v\n%s", err, res.Stdout)
	}
	if string(p.OS) != runtime.GOOS || p.User == "" {
		t.Fatalf("%+v", p)
	}
	wantArch := map[string]Arch{"arm64": "arm64", "amd64": "amd64"}[runtime.GOARCH]
	if wantArch != "" && p.Arch != wantArch {
		t.Fatalf("arch %q, want %q", p.Arch, wantArch)
	}
	if user := os.Getenv("USER"); user != "" && p.User != user {
		t.Fatalf("user %q, want %q", p.User, user)
	}
	if p.AboxInstalled {
		t.Logf("abox %s is installed here", p.AboxVersion)
	}
}
