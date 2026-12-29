package prompts_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/prompts"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const down = "\x1b[B"

var escape = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escape.ReplaceAllString(drawn, "") }

// ask runs args on a terminal that types keys (one choice per run: its program reads them all); answers are the
// questions' (apply?).
func (w *world) ask(keys string, answers []string, args ...string) (int, string, string) {
	w.t.Helper()
	w.h.Env.InTTY, w.h.Env.ErrTTY, w.h.Env.In = true, true, strings.NewReader(keys)
	w.h.Prompt.Answers = answers
	defer func() { w.h.Env.InTTY, w.h.Env.ErrTTY, w.h.Env.In = false, false, strings.NewReader("") }()
	return w.run(args...)
}

// backedUp: a backup of name kept at stamp, its text text.
func (w *world) backedUp(name, stamp, text string) {
	w.t.Helper()
	w.write(filepath.Join(adminfiles.BackupDir(w.home), strings.ReplaceAll(name, "/", "-")+".md."+stamp), text, 0o600)
}

// A verb not given its prompt on a terminal offers the box's prompts it acts on, each with its state; the choice goes
// on as the word would.
func TestAVerbAsksForThePromptItWasNotGiven(t *testing.T) {
	t.Run("show: the seven", func(t *testing.T) {
		w := newWorld(t)
		code, out, errOut := w.ask(down+"\r", nil, "prompts", "show")
		if code != 0 || out != w.def("run/build") || !strings.Contains(screen(errOut), "Which prompt?  run/build") {
			t.Fatalf("exit %d %q %q", code, out, errOut)
		}
	})
	t.Run("diff: yours", func(t *testing.T) {
		w := newWorld(t)
		w.mine("run/correct", "Correct {{ISSUE_JSON}}: {{FEEDBACK}}.\n", "an older default\n", true)
		w.mine("agent/reviewer", "Review it.\n", "", false)
		code, out, errOut := w.ask(down+"\r", nil, "prompts", "diff")
		if code != 0 || !strings.HasPrefix(out, "--- abox's default of agent/reviewer\n") ||
			!strings.Contains(screen(errOut), "Which prompt of yours?  agent/reviewer") {
			t.Fatalf("exit %d %q %q", code, out, errOut)
		}
	})
	t.Run("diff: none of yours", func(t *testing.T) {
		w := newWorld(t)
		if code, _, errOut := w.ask("\r", nil, "prompts", "diff"); code != 2 || !strings.Contains(errOut, "abox: no prompt of yours to choose from") {
			t.Fatalf("exit %d %q", code, errOut)
		}
	})
	t.Run("backups: those with backups", func(t *testing.T) {
		w := newWorld(t)
		w.backedUp("agent/lead", "20261110T120000.000Z", "Lead.\n")
		code, out, errOut := w.ask("\r", nil, "prompts", "backups")
		if code != 0 || !strings.HasPrefix(out, "STAMP ") || !strings.Contains(out, "abox prompts restore agent/lead STAMP") ||
			!strings.Contains(screen(errOut), "Which prompt with backups?  agent/lead") {
			t.Fatalf("exit %d %q %q", code, out, errOut)
		}
	})
	t.Run("edit: the seven", func(t *testing.T) {
		w := newWorld(t)
		w.edits = []func(string){func(p string) { w.write(p, build, 0o600) }}
		code, out, errOut := w.ask(down+"\r", []string{"y"}, "prompts", "edit")
		if code != 0 || !strings.HasSuffix(out, "run/build is yours: applied\n") || read(filepath.Join(w.src, "run", "build.md")) != build {
			t.Fatalf("exit %d %q %q", code, out, errOut)
		}
	})
	t.Run("reset: yours", func(t *testing.T) {
		w := newWorld(t)
		w.mine("run/build", build, w.def("run/build"), true)
		code, out, errOut := w.ask("\r", []string{"y"}, "prompts", "reset")
		if code != 0 || !strings.HasSuffix(out, "run/build is abox's default again. Yours is kept as a backup. Run sudo abox prompts backups run/build to see it\n") ||
			!strings.Contains(screen(errOut), "Which prompt of yours?  run/build") || read(filepath.Join(w.src, "run", "build.md")) != "<missing>" {
			t.Fatalf("exit %d %q %q", code, out, errOut)
		}
	})
	t.Run("keep: yours", func(t *testing.T) {
		w := newWorld(t)
		w.mine("run/correct", "Correct {{ISSUE_JSON}}: {{FEEDBACK}}.\n", "an older default\n", true)
		code, out, errOut := w.ask("\r", nil, "prompts", "keep")
		if code != 0 || !strings.HasSuffix(out, "run/correct is yours, written against abox's current default\n") ||
			read(filepath.Join(w.src, "base", "run", "correct.md")) != w.def("run/correct") {
			t.Fatalf("exit %d %q %q", code, out, errOut)
		}
	})
	t.Run("restore NAME: its backups, newest first", func(t *testing.T) {
		w := newWorld(t)
		w.mine("run/build", build, w.def("run/build"), true)
		w.backedUp("run/build", "20261101T080000.000Z", "Build {{ISSUE_JSON}} the old way.\n")
		w.backedUp("run/build", "20261105T093000.000Z", "Build {{ISSUE_JSON}} the newer way.\n")
		code, out, errOut := w.ask(down+"\r", []string{"y"}, "prompts", "restore", "run/build")
		if code != 0 || !strings.HasSuffix(out, "run/build is the backup 20261101T080000.000Z again\n") ||
			read(filepath.Join(w.src, "run", "build.md")) != "Build {{ISSUE_JSON}} the old way.\n" ||
			!strings.Contains(screen(errOut), "Which backup?  20261101T080000.000Z") {
			t.Fatalf("exit %d %q %q", code, out, errOut)
		}
	})
}

// A backup's line in the choice says when it was kept, its size, and whether its base is kept with it.
func TestABackupsNoteSaysItsDate(t *testing.T) {
	if got := prompts.BackupNote(adminfiles.Backup{Stamp: "20261105T093000.000Z", Bytes: 35, Base: true}); got != "2026-11-05 09:30 UTC · 35B · with its base" {
		t.Errorf("%q", got)
	}
}

// With a terminal but ABOX_NON_INTERACTIVE=1, a verb missing its prompt says its usage error, as without a terminal
// (TestNames), and changes nothing.
func TestNonInteractiveKeepsTheUsageError(t *testing.T) {
	w := newWorld(t)
	get := w.h.Env.Getenv
	w.h.Env.Getenv = func(k string) string {
		if k == "ABOX_NON_INTERACTIVE" {
			return "1"
		}
		return get(k)
	}
	for _, verb := range []string{"show", "diff", "backups", "edit", "reset", "keep"} {
		if code, out, errOut := w.ask("\r", nil, "prompts", verb); code != 2 || out != "" ||
			!strings.Contains(errOut, "abox: prompts "+verb+" takes one prompt's name: run/triage, ") {
			t.Errorf("%s: exit %d %q %q", verb, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"prompts", "restore"}, {"prompts", "restore", "run/build"}} {
		if code, _, errOut := w.ask("\r", nil, args...); code != 2 || !strings.Contains(errOut, "prompts restore takes a prompt's name and a backup's stamp") {
			t.Errorf("%v: exit %d %q", args, code, errOut)
		}
	}
	if len(w.editor) != 0 || w.runs != 0 {
		t.Errorf("editor %q, applies %d", w.editor, w.runs)
	}
}

// A write says one step and a summary; the plan and the apply's log are the details: with -v as they come, after a
// failure under "Details:".
func TestAWriteIsQuiet(t *testing.T) {
	w := newWorld(t)
	fail := false
	defer prompts.SetApply(func(_ context.Context, b *apply.Box, source string) error {
		w.runs++
		b.Started = true
		b.Info("deployed %s (the apply's log)", source)
		if fail {
			return errors.New("the fake apply failed")
		}
		set, _, _, err := apply.ReadPrompts(w.h.Env.FS, b.PromptsSource, nil)
		if err != nil {
			return err
		}
		return b.DeployPrompts(set)
	})()
	w.mine("run/build", build, w.def("run/build"), true)
	code, out, errOut := w.run("prompts", "reset", "--yes", "run/build")
	if code != 0 || out != "✓ Applied · nothing to restart\nrun/build is abox's default again. Yours is kept as a backup. Run sudo abox prompts backups run/build to see it\n" ||
		strings.Contains(errOut, "the apply's log") {
		t.Fatalf("quiet: exit %d %q %q", code, out, errOut)
	}

	w.mine("run/build", build, w.def("run/build"), true)
	code, out, _ = w.run("-v", "prompts", "reset", "--yes", "run/build")
	if code != 0 || !strings.Contains(out, "the apply's log") || !strings.Contains(out, "    - prompt run/build\n") ||
		!strings.Contains(out, "✓ Applied · nothing to restart\n") {
		t.Fatalf("-v: exit %d %q", code, out)
	}

	// asked: the plan is shown before the question, the log is still held
	w.mine("run/build", build, w.def("run/build"), true)
	w.h.Prompt.Answers = []string{"y"}
	code, out, _ = w.run("prompts", "reset", "run/build")
	if code != 0 || !strings.Contains(out, "    - prompt run/build\n") || strings.Contains(out, "the apply's log") {
		t.Fatalf("asked: exit %d %q", code, out)
	}

	w.mine("run/build", build, w.def("run/build"), true)
	fail = true
	code, out, errOut = w.run("prompts", "reset", "--yes", "run/build")
	if code != 1 || !strings.Contains(out, "✗ The configuration was not applied\n") || !strings.Contains(errOut, "Details:\n") ||
		!strings.Contains(errOut, "the apply's log") {
		t.Fatalf("a failure: exit %d %q %q", code, out, errOut)
	}
}

// clientWorld: this machine reaches the box prod over a fake ssh whose decode answers are answer.
func clientWorld(t *testing.T, answer string) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t", "ABOX_SSH_MUX": "0"})
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg := cli.NewRegistry()
	prompts.Register(reg, rc)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(answer)
	return h, reg
}

func sshCalls(h *clitest.Harness) []systest.FakeCall {
	var out []systest.FakeCall
	for _, c := range h.Runner.Recorded() {
		if c.Cmd.Name == "ssh" {
			out = append(out, c)
		}
	}
	return out
}

// From a client, a reading verb given its prompt is a decode request shown here; without it, on this terminal, the verb
// goes to the box's terminal (ssh -t) without the word, so the box asks; without a terminal, the usage error is this
// machine's, before any connection.
func TestAClientReadsAPromptOrAsksOnTheBox(t *testing.T) {
	h, reg := clientWorld(t, `{"name":"run/build","which":"default","text":"Build it.\n"}`)
	if code := h.Run(reg, "-b", "prod", "prompts", "show", "run/build", "--default"); code != 0 || h.Out.String() != "Build it.\n" {
		t.Fatalf("exit %d %q %q", code, h.Out.String(), h.Err.String())
	}
	calls := sshCalls(h)
	if len(calls) != 1 || slices.Contains(calls[0].Cmd.Args, "-t") || !strings.HasSuffix(calls[0].Cmd.Describe(), "prompts show --default run/build --json") {
		t.Fatalf("decode: %+v", calls)
	}

	for _, verb := range []string{"show", "diff", "backups"} {
		h, reg = clientWorld(t, "")
		if code := h.Run(reg, "-b", "prod", "prompts", verb); code != 2 || len(sshCalls(h)) != 0 ||
			!strings.Contains(h.Err.String(), "abox: prompts "+verb+" takes one prompt's name: ") {
			t.Fatalf("%s, no terminal: exit %d %q", verb, code, h.Err.String())
		}
		h, reg = clientWorld(t, "")
		h.Env.InTTY, h.Env.ErrTTY = true, true
		if code := h.Run(reg, "-b", "prod", "prompts", verb); code != 0 {
			t.Fatalf("%s: exit %d %q", verb, code, h.Err.String())
		}
		calls = sshCalls(h)
		if len(calls) != 1 || !slices.Contains(calls[0].Cmd.Args, "-t") || !strings.HasSuffix(calls[0].Cmd.Describe(), "prompts "+verb) {
			t.Errorf("%s, on a terminal: %+v", verb, calls)
		}
	}
}
