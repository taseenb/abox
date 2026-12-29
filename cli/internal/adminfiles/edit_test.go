package adminfiles_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// editRig: an admin's home, a scripted editor and a flow on them. Not root.
type editRig struct {
	t       *testing.T
	home    string
	file    string
	h       *clitest.Harness
	flow    *adminfiles.Flow
	edits   []func(path string)
	applied int
}

func newEditRig(t *testing.T, vars map[string]string) *editRig {
	t.Helper()
	home := t.TempDir()
	r := &editRig{t: t, home: home, file: filepath.Join(home, ".abox", "config.json")}
	env := map[string]string{"EDITOR": "ed-stub", "USER": "tester", "SSH_CLIENT": "203.0.113.9 51000 22"}
	for k, v := range vars {
		env[k] = v
	}
	r.h = clitest.New(env)
	r.h.Env.Executable = func() (string, error) { return "/usr/local/bin/abox", nil }
	r.h.Runner.On("ed-stub").Responds(func(c sys.Cmd) sys.Result {
		if len(r.edits) == 0 {
			return sys.Result{}
		}
		edit := r.edits[0]
		r.edits = r.edits[1:]
		edit(c.Args[len(c.Args)-1])
		return sys.Result{}
	})
	r.flow = &adminfiles.Flow{Env: &r.h.Env.Env, Admin: sys.Admin{User: "tester", Home: home, File: r.file},
		InProcess: func(context.Context, *flow.Env) error { r.applied++; return nil }}
	return r
}

func (r *editRig) write(content string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(r.file), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.file, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *editRig) read() string {
	data, err := os.ReadFile(r.file)
	if err != nil {
		return "<missing>"
	}
	return string(data)
}

func writes(content string) func(string) {
	return func(path string) { _ = os.WriteFile(path, []byte(content), 0o600) }
}

func (r *editRig) target(initial []byte) adminfiles.Target {
	return adminfiles.Target{Path: r.file, LockID: "config", Initial: initial, Check: func(_ context.Context, data []byte) []string {
		if strings.Contains(string(data), "bad") {
			return []string{r.file + ": line 1: bad is not allowed"}
		}
		return nil
	}}
}

func (r *editRig) run(t adminfiles.Target) (int, error) {
	err := r.flow.Run(context.Background(), t)
	var exit *flow.ExitError
	if errors.As(err, &exit) {
		return exit.Code, err
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func (r *editRig) lockFree() bool {
	lock, held, err := sys.TryLock(adminfiles.LockPath(r.home, "config"))
	if err != nil || !held {
		return false
	}
	lock.Release()
	return true
}

func (r *editRig) sudoCalls() int {
	n := 0
	for _, c := range r.h.Runner.Calls() {
		if strings.HasPrefix(c, "sudo ") {
			n++
		}
	}
	return n
}

func TestNoChangeAppliesNothing(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{}\n")
	if code, err := r.run(r.target(nil)); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	if r.h.Out.String() != "no change\n" || r.sudoCalls() != 0 || !r.lockFree() {
		t.Errorf("out %q, calls %q, lock free %v", r.h.Out.String(), r.h.Runner.Calls(), r.lockFree())
	}
	if calls := r.h.Runner.Calls(); len(calls) != 1 || calls[0] != "ed-stub "+r.file {
		t.Errorf("calls %q", calls)
	}
}

func TestAValidEditIsAppliedBySudo(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{}\n")
	r.edits = []func(string){writes("{\"x\": 1}\n")}
	r.h.Runner.On("sudo")
	if code, err := r.run(r.target(nil)); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	calls := r.h.Runner.Calls()
	if len(calls) != 2 || calls[1] != "sudo /usr/local/bin/abox config sync" || r.applied != 0 {
		t.Errorf("calls %q, in-process %d", calls, r.applied)
	}
	if r.read() != "{\"x\": 1}\n" || !r.lockFree() {
		t.Errorf("file %q", r.read())
	}

	r = newEditRig(t, nil)
	r.write("{}\n")
	r.edits = []func(string){writes("{\"x\": 2}\n")}
	r.h.Runner.On("sudo").Exits(130)
	if code, _ := r.run(r.target(nil)); code != 130 || !r.lockFree() {
		t.Errorf("exit %d", code)
	}
	// 130 is Ctrl-C at the apply's question, which says `not applied` itself; any other failure says where the edit is
	if strings.Contains(r.h.Err.String(), "is saved") {
		t.Errorf("stderr %q", r.h.Err.String())
	}
	r = newEditRig(t, nil)
	r.write("{}\n")
	r.edits = []func(string){writes("{\"x\": 3}\n")}
	r.h.Runner.On("sudo").Exits(1)
	want := "abox: " + r.file + " is saved. Run sudo abox config sync when you are ready\n"
	if code, _ := r.run(r.target(nil)); code != 1 || r.h.Err.String() != want || r.read() != "{\"x\": 3}\n" {
		t.Errorf("exit %d, stderr %q", code, r.h.Err.String())
	}
}

func TestRootAppliesInProcessAndEditsAsTheAdmin(t *testing.T) {
	r := newEditRig(t, nil)
	r.h.Env.IsRoot = func() bool { return true }
	uid, gid := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	r.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:" + uid + ":" + gid + "::" + r.home + ":/bin/bash\n")
	r.h.Runner.On("runuser").Responds(func(c sys.Cmd) sys.Result {
		writes("{\"y\": 1}\n")(c.Args[len(c.Args)-1])
		return sys.Result{}
	})
	r.write("{}\n")
	if code, err := r.run(r.target(nil)); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	want := "runuser -u tester -- env HOME=" + r.home + " USER=tester ed-stub " + r.file
	if !r.h.Runner.Called(want) || r.applied != 1 || r.sudoCalls() != 0 {
		t.Errorf("calls %q, applied %d", r.h.Runner.Calls(), r.applied)
	}
}

func TestAnInvalidEditCanBeEditedAgain(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{}\n")
	r.edits = []func(string){writes("bad\n"), writes("good\n")}
	r.h.Prompt.Answers = []string{""}
	r.h.Runner.On("sudo")
	if code, err := r.run(r.target(nil)); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	if got := r.h.Err.String(); got != r.file+": line 1: bad is not allowed\n" {
		t.Errorf("stderr %q", got)
	}
	if q := r.h.Prompt.Questions; len(q) != 1 || q[0] != "Edit the file again or discard your changes? [E/d] " {
		t.Errorf("questions %q", q)
	}
	if r.read() != "good\n" || r.sudoCalls() != 1 {
		t.Errorf("file %q, calls %q", r.read(), r.h.Runner.Calls())
	}
}

func TestDiscardRestoresTheSnapshot(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{\"keep\": true}\n")
	r.edits = []func(string){writes("bad\n")}
	r.h.Prompt.Answers = []string{"d"}
	if code, err := r.run(r.target(nil)); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	if r.read() != "{\"keep\": true}\n" || r.sudoCalls() != 0 || !r.lockFree() {
		t.Errorf("file %q, calls %q", r.read(), r.h.Runner.Calls())
	}
	if !strings.Contains(r.h.Out.String(), "discarded: "+r.file+" is as it was") {
		t.Errorf("out %q", r.h.Out.String())
	}
}

func TestCtrlCAtTheQuestionLeavesTheFile(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{}\n")
	r.edits = []func(string){writes("bad\n")}
	r.h.Prompt.Fail = sys.ErrInterrupted
	if code, _ := r.run(r.target(nil)); code != 130 {
		t.Fatalf("exit %d", code)
	}
	if r.read() != "bad\n" || r.sudoCalls() != 0 || !r.lockFree() {
		t.Errorf("file %q, calls %q, lock free %v", r.read(), r.h.Runner.Calls(), r.lockFree())
	}
}

func TestANewFileStartsAsTheSkeleton(t *testing.T) {
	r := newEditRig(t, nil)
	r.h.Runner.On("sudo")
	if code, err := r.run(r.target([]byte("skeleton\n"))); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	if info, err := os.Stat(r.file); err != nil || info.Mode().Perm() != 0o600 || r.read() != "skeleton\n" || r.sudoCalls() != 1 {
		t.Errorf("file %q %v, calls %q", r.read(), info, r.h.Runner.Calls())
	}

	r = newEditRig(t, nil)
	r.edits = []func(string){writes("bad\n")}
	r.h.Prompt.Answers = []string{"d"}
	if code, err := r.run(r.target([]byte("skeleton\n"))); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	if r.read() != "<missing>" || !strings.Contains(r.h.Out.String(), "discarded: "+r.file+" removed") {
		t.Errorf("file %q, out %q", r.read(), r.h.Out.String())
	}

	r = newEditRig(t, nil)
	if _, err := r.run(r.target(nil)); err == nil || err.Error() != "no file at "+r.file {
		t.Errorf("no skeleton: %v", err)
	}
}

// A link on the way to a new file is refused, never followed.
func TestANewFileMakesItsDirectories(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{}\n")
	opencode := filepath.Join(r.home, ".abox", "opencode")
	if err := os.Mkdir(opencode, 0o755); err != nil {
		t.Fatal(err)
	}
	r.file = filepath.Join(opencode, "skills", "review", "SKILL.md")
	r.h.Runner.On("sudo")
	if code, err := r.run(adminfiles.Target{Path: r.file, LockID: "opencode-skill-review", Initial: []byte("skill\n"), Mode: 0o644}); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	for dir, want := range map[string]os.FileMode{opencode: 0o755, filepath.Join(opencode, "skills"): 0o700, filepath.Dir(r.file): 0o700} {
		if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v", dir, info)
		}
	}
	if info, err := os.Stat(r.file); err != nil || info.Mode().Perm() != 0o644 || r.read() != "skill\n" {
		t.Errorf("file %q %v", r.read(), info)
	}

	r = newEditRig(t, nil)
	r.write("{}\n")
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(r.home, ".abox", "opencode")); err != nil {
		t.Fatal(err)
	}
	r.file = filepath.Join(r.home, ".abox", "opencode", "agents", "docs.md")
	if _, err := r.run(adminfiles.Target{Path: r.file, LockID: "opencode-agent-docs", Initial: []byte("agent\n")}); err == nil ||
		!strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("link: %v", err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("written through the link: %v", entries)
	}
}

func TestRemoveAsksDeletesAndApplies(t *testing.T) {
	r := newEditRig(t, nil)
	dir := filepath.Join(r.home, ".abox", "opencode", "skills", "review")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("x\n"), 0o644)
	target := adminfiles.Removal{Paths: []string{dir}, LockID: "opencode-skill-review", What: "skill review"}
	r.h.Prompt.Answers = []string{"y"}
	r.h.Runner.On("sudo")
	if err := r.flow.Remove(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) || r.sudoCalls() != 1 ||
		r.h.Prompt.Questions[0] != "Remove skill review ("+dir+")? [y/N] " || !strings.Contains(r.h.Out.String(), "removed skill review\n") {
		t.Errorf("yes: %v, calls %q, questions %q, out %q", err, r.h.Runner.Calls(), r.h.Prompt.Questions, r.h.Out.String())
	}

	for _, c := range []struct {
		answer string
		fail   error
		code   int
	}{{"", nil, 0}, {"n", nil, 0}, {"", sys.ErrInterrupted, 130}} {
		r = newEditRig(t, nil)
		_ = os.MkdirAll(dir, 0o700)
		r.h.Prompt.Answers, r.h.Prompt.Fail = []string{c.answer}, c.fail
		err := r.flow.Remove(context.Background(), adminfiles.Removal{Paths: []string{dir}, LockID: "x", What: "skill review"})
		var exit *flow.ExitError
		code := 0
		if errors.As(err, &exit) {
			code = exit.Code
		} else if err != nil {
			code = 1
		}
		if _, serr := os.Lstat(dir); serr != nil || code != c.code || r.sudoCalls() != 0 {
			t.Errorf("%q %v: exit %d, kept %v, calls %q", c.answer, c.fail, code, serr == nil, r.h.Runner.Calls())
		}
	}
}

func TestASecondEditorIsRefused(t *testing.T) {
	r := newEditRig(t, map[string]string{"SUDO_USER": "alice"})
	r.write("{}\n")
	path := adminfiles.LockPath(r.home, "config")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	other, held, err := sys.TryLock(path)
	if err != nil || !held {
		t.Fatal(err)
	}
	_ = other.Record([]byte(`{"user":"bob","pid":4242,"ssh_client":"198.51.100.7","since":"2026-11-10 11:00:00 UTC"}`))
	_, err = r.run(r.target(nil))
	want := r.file + " is already being edited by bob since 2026-11-10 11:00:00 UTC (pid 4242, from 198.51.100.7)"
	if err == nil || err.Error() != want || len(r.h.Runner.Calls()) != 0 {
		t.Errorf("refusal %v, calls %q", err, r.h.Runner.Calls())
	}
	other.Release()

	var during adminfiles.Holder
	r.edits = []func(string){func(string) {
		data, _ := os.ReadFile(path)
		_ = json.Unmarshal(data, &during)
	}}
	if code, err := r.run(r.target(nil)); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	if during.User != "alice" || during.PID != os.Getpid() || during.SSHClient != "203.0.113.9" ||
		during.Since != "2026-11-10 12:00:00 UTC" {
		t.Errorf("holder %+v", during)
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("locks dir %v", info)
	}
}

func TestEditorFailures(t *testing.T) {
	r := newEditRig(t, map[string]string{"EDITOR": "nope -w"})
	r.h.Runner.On("nope -w").Fails(sys.ErrNotFound)
	_, err := r.run(r.target([]byte("skeleton\n")))
	if err == nil || err.Error() != `could not run the editor "nope -w" because it was not found. Set VISUAL or EDITOR to one program` ||
		r.read() != "<missing>" || !r.lockFree() {
		t.Errorf("not found: %v, file %q", err, r.read())
	}

	r = newEditRig(t, map[string]string{"EDITOR": "quitter"})
	r.write("{}\n")
	r.h.Runner.On("quitter").Exits(1)
	_, err = r.run(r.target(nil))
	if err == nil || !strings.Contains(err.Error(), `the editor "quitter" exited with status 1`) || r.sudoCalls() != 0 {
		t.Errorf("exit 1: %v", err)
	}
}

func TestALinkedLockFileIsRefused(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{}\n")
	path := adminfiles.LockPath(r.home, "config")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(r.target(nil)); err == nil || !strings.Contains(err.Error(), "could not take the lock") {
		t.Errorf("err %v", err)
	}
	if data, _ := os.ReadFile(victim); string(data) != "keep" {
		t.Errorf("victim %q", data)
	}
}

// No empty skills/NAME/ is left to block every apply.
func TestDiscardingANewFileTakesItsDirectoriesAway(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{}\n")
	opencode := filepath.Join(r.home, ".abox", "opencode")
	if err := os.Mkdir(opencode, 0o755); err != nil {
		t.Fatal(err)
	}
	r.file = filepath.Join(opencode, "skills", "review", "SKILL.md")
	r.edits = []func(string){writes("bad\n")}
	r.h.Prompt.Answers = []string{"d"}
	target := r.target([]byte("skill\n"))
	target.LockID = "opencode-skill-review"
	if code, err := r.run(target); code != 0 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	for _, gone := range []string{r.file, filepath.Dir(r.file), filepath.Join(opencode, "skills")} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("%s stayed", gone)
		}
	}
	if _, err := os.Lstat(opencode); err != nil {
		t.Errorf("a directory that was there went: %v", err)
	}
}

func TestADiscardNeverUndoesAConcurrentWrite(t *testing.T) {
	r := newEditRig(t, nil)
	r.write("{\"keep\": true}\n")
	r.edits = []func(string){writes("bad\n")}
	r.h.Prompt.Answers = []string{"d"}
	target := r.target(nil)
	check := target.Check
	target.Check = func(ctx context.Context, data []byte) []string {
		problems := check(ctx, data)
		_ = os.WriteFile(r.file, []byte("{\"written\": \"by ext add\"}\n"), 0o600)
		return problems
	}
	if _, err := r.run(target); err == nil || !strings.Contains(err.Error(), "changed while the question was open") {
		t.Fatalf("%v", err)
	}
	if r.read() != "{\"written\": \"by ext add\"}\n" {
		t.Errorf("the other command's write was undone: %q", r.read())
	}
}

// A non-editor writer (the web's operation) holds the same lock; an editor is refused with the web's words.
func TestAWebHolderIsNamedAndReleased(t *testing.T) {
	r := newEditRig(t, map[string]string{"SUDO_USER": "alice"})
	r.write("{}\n")
	held, err := r.flow.Hold(context.Background(), "config", r.file, adminfiles.Holder{User: "tester", Via: "web"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.run(r.target(nil))
	want := r.file + " is being edited in the web UI by tester since 2026-11-10 12:00:00 UTC"
	if err == nil || err.Error() != want || len(r.h.Runner.Calls()) != 0 {
		t.Errorf("refusal %v, calls %q", err, r.h.Runner.Calls())
	}
	var busy *adminfiles.BusyError
	_, err = r.flow.Hold(context.Background(), "config", r.file, adminfiles.Holder{User: "tester", Via: "web"})
	if !errors.As(err, &busy) || busy.Words != want {
		t.Errorf("a second holder: %v", err)
	}
	backup := filepath.Join(r.home, ".abox", "backups", "config.json.20261110T120000.000Z")
	if err := held.Write(backup, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(backup); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the backup: %v", err)
	}
	if info, err := os.Stat(filepath.Dir(backup)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the backups' directory: %v", err)
	}
	held.Release()
	if !r.lockFree() {
		t.Fatal("the lock is still held after Release")
	}
	r.edits = []func(string){writes(`{"a": 1}` + "\n")}
	r.h.Runner.On("sudo")
	if code, err := r.run(r.target(nil)); code != 0 || err != nil || r.read() != `{"a": 1}`+"\n" {
		t.Errorf("after the release: exit %d %v", code, err)
	}
}
