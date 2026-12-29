package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func TestStageSendsTheTreeAndReturnsTheDirectory(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("/tmp/abox-src.Ab12Cd\n")
	tree := Tree{Version: "1.2.3", Data: []byte("TARBYTES")}
	dir, err := r.x.Stage(context.Background(), r.sess, prod, tree)
	if err != nil || dir != "/tmp/abox-src.Ab12Cd" {
		t.Fatalf("%q %v", dir, err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 1 || calls[0].Stdin != "TARBYTES" {
		t.Fatalf("one connection, carrying exactly the tree: %v stdin %q", r.runner.Calls(), calls[0].Stdin)
	}
	cmd := remoteOf(calls[0])
	if !strings.HasPrefix(cmd, "sh -c ") || strings.Contains(cmd, "sudo") || !strings.Contains(cmd, "mktemp -d") || !strings.Contains(cmd, "tar -xzf -") {
		t.Fatalf("the tree is unpacked by the user it logs in as, not by root: %s", cmd)
	}
}

// macOS's TMPDIR ends in a slash, so mktemp answers with a double slash: the same directory, not to be refused.
func TestAStagingDirectoryWithADoubleSlashIsTheSameDirectory(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("/var/tmp//abox-src.Ab12Cd\n")
	dir, err := r.x.Stage(context.Background(), r.sess, prod, Tree{Data: []byte("x")})
	if err != nil || dir != "/var/tmp/abox-src.Ab12Cd" {
		t.Fatalf("%q %v", dir, err)
	}
	tree, err := PackSource(context.Background(), osSession(), writeTree(t, "1.2.3", nil), ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir() + "/"
	res, err := sys.OSRunner{}.Run(context.Background(), sys.Cmd{Name: "sh", Args: []string{"-c", scriptStage, "sh"}, Stdin: strings.NewReader(string(tree.Data)), Env: []string{"TMPDIR=" + tmp}})
	if err != nil || !res.OK() || strings.Contains(string(res.Stdout), "//") {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestAStageAnswerThatIsNotAStagingDirectoryIsRefused(t *testing.T) {
	for _, answer := range []string{"", "\n", "relative/abox-src.X", "/tmp/abox-src.X\n/etc/passwd\n", "/tmp/../etc/abox-src.X", "/tmp/abox src.X", "/tmp/other", "/tmp/abox-src.", "$(id)", "/tmp/abox-src.X; rm -rf /", "/" + strings.Repeat("a", 300) + "/abox-src.X"} {
		r := newRig(nil)
		r.runner.OnCmd(anySSH).Prints(answer)
		if dir, err := r.x.Stage(context.Background(), r.sess, prod, Tree{Data: []byte("x")}); err == nil || dir != "" || !strings.Contains(err.Error(), "directory") {
			t.Errorf("%q: %q %v", answer, dir, err)
		}
	}
}

func TestAnInterruptedStreamIsSilentAndLeavesNoDirectory(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Fails(context.Canceled)
	dir, err := r.x.Stage(context.Background(), r.sess, prod, Tree{Data: []byte("x")})
	if code, ok := ExitCodeOf(err); !ok || code != 130 || dir != "" {
		t.Fatalf("%q %v", dir, err)
	}
}

func TestAFailedUnpackIsExplainedAsTheBoxsOwn(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Exits(1).Complains("tar: Unexpected EOF in archive\n")
	_, err := r.x.Stage(context.Background(), r.sess, prod, Tree{Data: []byte("x")})
	if err == nil || !strings.Contains(err.Error(), "could not unpack") || !strings.Contains(r.err.String(), "Unexpected EOF") {
		t.Fatalf("%v / %q", err, r.err.String())
	}
}

func TestTheStageScriptUnpacksInARealShell(t *testing.T) {
	tree, err := PackSource(context.Background(), osSession(), writeTree(t, "1.2.3", map[string]string{"web/dist/index.html": "ui\n"}), ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	run := func(data []byte, tmp string) (sys.Result, error) {
		return sys.OSRunner{}.Run(context.Background(), sys.Cmd{Name: "sh", Args: []string{"-c", scriptStage, "sh"}, Stdin: strings.NewReader(string(data)),
			Env: []string{"TMPDIR=" + tmp}})
	}
	tmp := t.TempDir()
	res, err := run(tree.Data, tmp)
	if err != nil || !res.OK() {
		t.Fatalf("%v %+v", err, res)
	}
	dir := strings.TrimSpace(string(res.Stdout))
	if !stagedDir.MatchString(dir) || filepath.Dir(dir) != tmp {
		t.Fatalf("the script answered %q, which the client would not accept", dir)
	}
	info, err := os.Stat(filepath.Join(dir, "lib", "install.sh"))
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("%v %v", info, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "web", "dist", "index.html")); string(b) != "ui\n" {
		t.Fatalf("%q", b)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o755 {
		// the user's to write; readable by root's sandboxed host calls (a dynamic account), which run its exports
		t.Fatalf("the directory is the user's to write and readable by others: %v %v", info, err)
	}
	tmp2 := t.TempDir()
	res, err = run(tree.Data[:len(tree.Data)/2], tmp2)
	if err != nil || res.OK() {
		t.Fatalf("a truncated stream must fail: %v %+v", err, res)
	}
	if left, _ := os.ReadDir(tmp2); len(left) != 0 {
		t.Fatalf("a failed unpack left %d entries behind", len(left))
	}
}

func TestUnstageRemovesOnlyAStagingDirectory(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH)
	if err := r.x.Unstage(context.Background(), r.sess, prod, "/tmp/abox-src.Ab12Cd"); err != nil {
		t.Fatal(err)
	}
	want := sshHead + "-T -- admin@box.example.com rm -rf -- /tmp/abox-src.Ab12Cd"
	if got := r.runner.Calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("got %v\nwant %s", got, want)
	}
	for _, bad := range []string{"", "/", "/tmp", "/home/admin", "/tmp/abox-src.", "/tmp/x/../abox-src.a", "/tmp/abox-src.a b", "tmp/abox-src.a", "/tmp/abox-src.a/../..", "/tmp/abox-src.X;id"} {
		r := newRig(nil)
		if err := r.x.Unstage(context.Background(), r.sess, prod, bad); err == nil || len(r.runner.Calls()) != 0 {
			t.Errorf("%q: %v %v", bad, err, r.runner.Calls())
		}
	}
}

// A temporary directory with a character the client rejects: the script refuses before it unpacks.
func TestAStagingDirectoryTheClientWouldRefuseIsNotLeftBehind(t *testing.T) {
	tree, err := PackSource(context.Background(), osSession(), writeTree(t, "1.2.3", nil), ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	for _, odd := range []string{"with space", "tilde~dir", "at@sign", "quote'd"} {
		tmp := filepath.Join(t.TempDir(), odd)
		if err := os.Mkdir(tmp, 0o755); err != nil {
			t.Fatal(err)
		}
		var errs strings.Builder
		res, err := sys.OSRunner{}.Run(context.Background(), sys.Cmd{Name: "sh", Args: []string{"-c", scriptStage, "sh"}, Stdin: strings.NewReader(string(tree.Data)),
			Env: []string{"TMPDIR=" + tmp}, Stderr: &errs})
		if err != nil || res.OK() {
			t.Fatalf("%q: the script must fail: %v %+v", odd, err, res)
		}
		if left, _ := os.ReadDir(tmp); len(left) != 0 {
			t.Errorf("%q: %d entries were left behind", odd, len(left))
		}
		if !strings.Contains(errs.String(), "TMPDIR") {
			t.Errorf("%q: the person is not told what to change: %q", odd, errs.String())
		}
		if len(res.Stdout) != 0 {
			t.Errorf("%q: it answered with a path: %q", odd, res.Stdout)
		}
	}
	tmp := filepath.Join(t.TempDir(), "a.b-c_d+e")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := sys.OSRunner{}.Run(context.Background(), sys.Cmd{Name: "sh", Args: []string{"-c", scriptStage, "sh"}, Stdin: strings.NewReader(string(tree.Data)), Env: []string{"TMPDIR=" + tmp}})
	if err != nil || !res.OK() || !validStagedDir(strings.TrimSpace(string(res.Stdout))) {
		t.Fatalf("%v %+v", err, res)
	}
}
