package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const optestConfig = `{"extensions": {"optest": {}}}`

// withOptest adds testdata/optest (four ops) to the catalog.
func (w *extWorld) withOptest() {
	w.t.Helper()
	if err := sys.CopyTree("testdata/optest", filepath.Join(w.catalog, "optest")); err != nil {
		w.t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		w.t.Fatalf("%v\n%s", err, w.text())
	}
}

func (w *extWorld) opsRows() map[string]ext.OpCatalogEntry {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(w.p.Etc, ext.OpsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var rows map[string]ext.OpCatalogEntry
	if err := json.Unmarshal(data, &rows); err != nil {
		w.t.Fatal(err)
	}
	return rows
}

func props(c sys.Cmd) []string {
	var out []string
	for _, a := range c.Args {
		if p, ok := strings.CutPrefix(a, "--property="); ok {
			out = append(out, p)
		}
	}
	return out
}

// The op runs as the extension in a transient unit with its services' sandbox, only its credentials, its bound; the
// request is stdin only (a secret never on argv); the answer is stdout, at most 1 MiB; a run past its bound is stopped.
func TestAnOpRunsAsTheExtension(t *testing.T) {
	w := newExtWorld(t)
	w.withOptest()
	w.mustApply(w.desired(optestConfig))
	r := &OpRunner{e: w.e}

	call, err := r.Prepare("optest", "seal")
	if err != nil {
		t.Fatal(err)
	}
	p := props(call.Cmd)
	for _, want := range []string{"DynamicUser=yes", "User=optest", "RuntimeDirectoryPreserve=yes", "RuntimeMaxSec=60",
		"ProtectSystem=strict", "PrivateNetwork=yes", "SyslogIdentifier=abox-op-optest", "UMask=0077"} {
		if !slices.Contains(p, want) {
			t.Errorf("no %s in %q", want, p)
		}
	}
	if slices.ContainsFunc(p, func(s string) bool { return strings.HasPrefix(s, "LoadCredentialEncrypted=") }) {
		t.Errorf("an unsealed supplied credential is loaded: %q", p)
	}
	if !strings.HasPrefix(call.Unit, "abox-op-optest_seal-") || len(call.Unit) != len("abox-op-optest_seal-")+8 {
		t.Errorf("unit %s", call.Unit)
	}
	// only the op's own credentials are loaded
	if err := os.WriteFile(filepath.Join(w.p.Credstore, box.CredentialFile("optest_key")), []byte("sealed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	call, _ = r.Prepare("optest", "seal")
	p = props(call.Cmd)
	loads := slices.DeleteFunc(slices.Clone(p), func(s string) bool { return !strings.HasPrefix(s, "LoadCredentialEncrypted=") })
	if len(loads) != 1 || !strings.HasPrefix(loads[0], "LoadCredentialEncrypted=optest_key:") {
		t.Errorf("loaded %q", loads)
	}
	if !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, "/run/credentials/"+call.Unit+".service") }) {
		t.Errorf("the unit's credentials' folder is not bound in: %q", p)
	}
	if begin, _ := r.Prepare("optest", "begin"); !slices.Contains(props(begin.Cmd), "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6") ||
		slices.Contains(props(begin.Cmd), "PrivateNetwork=yes") {
		t.Errorf("a networked op: %q", props(begin.Cmd))
	}

	// the token is on stdin, never on argv
	opBin := filepath.Join(w.catalog, "optest", "bin", "op")
	echo, err := r.Prepare("optest", "echo")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(props(echo.Cmd), "RuntimeMaxSec=10") || echo.Cmd.Timeout != 10*time.Second+CheckGrace {
		t.Errorf("echo's bound: %q %v", props(echo.Cmd), echo.Cmd.Timeout)
	}
	w.run.On(opBin).Prints(`{"result": {"said": "hi"}}`).Once()
	out, exit, err := echo.Run(context.Background(), w.run, OpRequest{Op: "echo", Args: map[string]any{"word": "hi", "token": "tok-s3cr3t"}}, nil)
	if err != nil || exit != 0 || string(out) != `{"result": {"said": "hi"}}` {
		t.Fatalf("echo: %q %d %v", out, exit, err)
	}
	calls := slices.DeleteFunc(w.run.Recorded(), func(c systest.FakeCall) bool { return c.Cmd.Name != "systemd-run" })
	last := calls[len(calls)-1]
	if strings.Contains(strings.Join(last.Cmd.Args, " "), "tok-s3cr3t") || !strings.Contains(last.Stdin.Text(), "tok-s3cr3t") {
		t.Errorf("the secret's place: argv %q", last.Cmd.Args)
	}
	if !strings.HasSuffix(strings.Join(last.Cmd.Args, " "), filepath.Join(w.catalog, "optest", "bin", "op")+" echo") {
		t.Errorf("argv %q", last.Cmd.Args)
	}

	w.run.On(opBin).Prints(strings.Repeat("x", ext.OpAnswerMax+1)).Once()
	if out, _, err := echo.Run(context.Background(), w.run, OpRequest{Op: "echo"}, nil); !errors.Is(err, ErrAnswerTooLong) || out != nil {
		t.Errorf("1 MiB + 1: %d bytes, %v", len(out), err)
	}
	w.run.On(opBin).Prints(`{"result": {}}`).Exits(1).Once()
	if out, exit, err := echo.Run(context.Background(), w.run, OpRequest{Op: "echo"}, nil); err == nil || out != nil || exit != 1 ||
		!strings.Contains(err.Error(), "failed in the unit "+echo.Unit+" (exit 1). To see its log, run abox [-b BOX] journal --ext optest") {
		t.Errorf("a failed op: %q %d %v", out, exit, err)
	}
}

// Each apply writes the web server's op rows: installed ops in, a changed op a new consent (refused until the update),
// a removed extension's out.
func TestTheOpsFileFollowsTheExtensions(t *testing.T) {
	w := newExtWorld(t)
	w.withOptest()
	if rows := w.opsRows(); rows != nil {
		t.Fatalf("before: %v", rows)
	}
	w.mustApply(w.desired(optestConfig))
	rows := w.opsRows()
	if len(rows) != 4 || !rows["optest.seal"].Write || !rows["optest.seal"].Sensitive || rows["optest.begin"].Handoff != "optest.finish" ||
		!rows["optest.finish"].Callback || rows["optest.echo"].Write || rows["optest.echo"].TimeoutS != 10 {
		t.Fatalf("rows %+v", rows)
	}
	info, _ := os.Stat(filepath.Join(w.p.Etc, ext.OpsFile))
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	r := &OpRunner{e: w.e}
	if _, err := r.Prepare("optest", "nope"); !errors.Is(err, ErrOpRefused) {
		t.Errorf("an undeclared op: %v", err)
	}
	if _, err := r.Prepare("ext-test", "echo"); !errors.Is(err, ErrOpRefused) {
		t.Errorf("an extension not installed: %v", err)
	}

	file := filepath.Join(w.catalog, "optest", "extension.json")
	data, _ := os.ReadFile(file)
	changed := strings.Replace(string(data), `"summary": "Echo the request"`, `"summary": "Echo the request, louder"`, 1)
	if err := os.WriteFile(file, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	r = &OpRunner{e: w.e}
	if _, err := r.Prepare("optest", "echo"); !errors.Is(err, ErrOpRefused) || !strings.Contains(err.Error(), "that you approved") {
		t.Errorf("an op of a changed folder: %v", err)
	}
	if plan, err := w.e.Plan(w.desired(optestConfig)); err != nil || len(plan) != 1 || plan[0].Action != ext.ActionUpdate {
		t.Errorf("a changed op is an update: %+v %v", plan, err)
	}
	w.mustApply(w.desired(optestConfig))
	if _, err := r.Prepare("optest", "echo"); err != nil {
		t.Errorf("after the update: %v", err)
	}

	w.mustApply(w.desired(`{}`))
	if rows := w.opsRows(); rows != nil {
		t.Errorf("after the removal: %v", rows)
	}
}

// An op's unit makes /run/ID (kept by RuntimeDirectoryPreserve=yes): an ops-only extension still loses it on removal,
// or re-adding it is refused.
func TestRemovingAnOpsOnlyExtensionTakesItsRunFolder(t *testing.T) {
	w := newExtWorld(t)
	w.withOptest()
	w.mustApply(w.desired(optestConfig))
	writeTestFile(t, filepath.Join(w.root, "run/private/optest/x"), "x", 0o600)
	if err := os.Symlink("private/optest", filepath.Join(w.root, "run/optest")); err != nil {
		t.Fatal(err)
	}
	w.mustApply(ext.Desired{})
	for _, p := range []string{"run/optest", "run/private/optest"} {
		if _, err := os.Lstat(filepath.Join(w.root, p)); err == nil {
			t.Errorf("/%s is still there: adding optest again would be refused", p)
		}
	}
}

// The installer's test of a credential runs before the extension is installed: only an extension of the release's tree,
// only an op that takes the credential.
func TestATestBeforeTheInstallIsForTheReleasesExtensionsOnly(t *testing.T) {
	w := newExtWorld(t)
	w.withOptest()
	r := &OpRunner{e: w.e}
	if call, err := r.PrepareTest("optest", "optest_key", "/staged", nil); call != nil || err != nil {
		t.Errorf("an extension with no test op: %v %v", call, err)
	}
	m := w.e.Cat["optest"]
	seal := m.Ops["seal"]
	m.Ops[ext.TestOp] = ext.AdminOp{Summary: "Test the key", Run: seal.Run, Credentials: []string{"optest_key"}}
	call, err := r.PrepareTest("optest", "optest_key", "/staged", map[string]any{"mode": "on"})
	if err != nil || !slices.Contains(props(call.Cmd), "LoadCredentialEncrypted=optest_key:/staged") {
		t.Fatalf("%v %v", call, err)
	}
	if call, err := r.PrepareTest("optest", "optest_made", "/staged", nil); call != nil || err != nil {
		t.Errorf("a credential that the test does not take: %v %v", call, err)
	}
	m.Dir = filepath.Join(t.TempDir(), "optest")
	for _, id := range []string{"optest", "nope"} {
		if _, err := r.PrepareTest(id, "optest_key", "/staged", nil); !errors.Is(err, ErrOpRefused) {
			t.Errorf("%s, not the release's: %v", id, err)
		}
	}
}
