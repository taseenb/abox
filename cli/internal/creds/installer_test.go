package creds

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The installer's operations run in its process: the call's session, a prompter over its environment, no terminal,
// stdin only what is handed over, the run's catalog key; a failure is `abox: MSG` (apply.ErrSaid), 130 the interrupt.
func TestTheInstallersOperationsGetTheCallsEnvironment(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	parent := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	parent.Env.InTTY, parent.Env.OutTTY, parent.Env.ErrTTY = true, true, true
	parent.Env.In = strings.NewReader("the installer's own stdin")
	in := Installer{Env: &parent.Env.Env}

	var out, errOut bytes.Buffer
	s := parent.Env.Session
	s.Out, s.Err = &out, &errOut
	vars := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_TEST_PROMPTS": "/answers", "ABOX_USER": "abox"}
	s.Getenv = func(k string) string { return vars[k] }
	c := apply.CredCall{Ctx: context.Background(), S: s, Exe: "/opt/abox/bin/abox", CatalogKey: "42"}
	var seen *World
	if err := in.run(c, nil, nil, func(w *World) error { seen = w; return nil }); err != nil {
		t.Fatal(err)
	}
	e := seen.e
	exe, _ := e.Executable()
	rest, _ := io.ReadAll(e.In)
	if exe != "/opt/abox/bin/abox" || e.InTTY || e.OutTTY || e.ErrTTY || e.Getenv("ABOX_USER") != "abox" || len(rest) != 0 || seen.ab.Cat.CacheKey != "42" {
		t.Errorf("the operation's environment: exe %q tty %v/%v/%v user %q stdin %q key %q", exe, e.InTTY, e.OutTTY, e.ErrTTY, e.Getenv("ABOX_USER"), rest, seen.ab.Cat.CacheKey)
	}
	if p, ok := e.Prompt.(sys.ScriptedPrompter); !ok || p.Path != "/answers" || p.Err != &errOut {
		t.Errorf("the prompter: %#v", e.Prompt)
	}
	if !parent.Env.OutTTY {
		t.Error("the installer's own environment changed")
	}

	// what the installer hands over is the operation's stdin
	if err := in.run(c, strings.NewReader("the key"), nil, func(w *World) error {
		got, _ := io.ReadAll(w.e.In)
		if string(got) != "the key" {
			t.Errorf("stdin %q", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// what an operation prints is sealed: a terminal escape is a '?' on both streams
	out.Reset()
	errOut.Reset()
	if err := in.run(c, nil, nil, func(w *World) error {
		_, _ = io.WriteString(w.e.Out, "a\x1b]0;x\x07b\n")
		_, _ = io.WriteString(w.e.Err, "c\x1b[2Jd\n")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a?]0;x?b\n" || errOut.String() != "c?[2Jd\n" {
		t.Errorf("not sealed: out %q err %q", out.String(), errOut.String())
	}

	for _, tc := range []struct {
		err  error
		want error
		said string
	}{
		{flow.Exit(130), sys.ErrInterrupted, ""},
		{flow.Exit(1), apply.ErrSaid, ""},
		{errors.New("it broke"), apply.ErrSaid, "abox: it broke\n"},
		{flow.Usagef("a usage"), apply.ErrSaid, "abox: a usage\n"},
	} {
		errOut.Reset()
		if err := in.run(c, nil, nil, func(*World) error { return tc.err }); !errors.Is(err, tc.want) || errOut.String() != tc.said {
			t.Errorf("%v: %v %q", tc.err, err, errOut.String())
		}
	}
}
