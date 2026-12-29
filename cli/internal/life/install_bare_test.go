package life

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// --ext none adds no extension but the harness, not even the release's defaults; with another --ext it is refused.
func TestExtNoneLeavesTheDefaultsOut(t *testing.T) {
	o, err := ParseInstallArgs([]string{"--harness", "none", "--ext", "none"})
	if err != nil || !o.NoDefaults || len(o.Exts) != 0 || o.Harness != "none" {
		t.Fatalf("%v %+v", err, o)
	}
	_, err = ParseInstallArgs([]string{"--ext", "none", "--ext", "docker"})
	if !errors.Is(err, ErrInstallUsage) || err.Error() != "usage: --ext none adds no extension, so it cannot go with --ext docker. Give one of them (try --help)" {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(InstallUsage, "none: add no extension but the harness, not even the release's defaults") ||
		!strings.Contains(InstallUsage, "--harness none leaves the harness out too") ||
		!strings.Contains(InstallUsage, "sudo abox ext add ID") {
		t.Errorf("the help does not say --ext none:\n%s", InstallUsage)
	}
}

// An install with --harness none --ext none has an empty extensions, asks nothing about one, and records no default
// in defaults_added, so a later ext add github is the person's.
func TestAnInstallWithNoHarnessAndExtNoneAddsNoExtension(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, interactive := range []bool{false, true} {
		w := newAdminWorld(t)
		w.a.Box.Src, w.a.NonInteractive, w.a.NoDefaults, w.a.Harness = src, !interactive, true, ""
		if err := w.a.createSource(); err != nil {
			t.Fatal(err)
		}
		w.out.Reset()
		if err := w.a.extensions(w.a.file()); err != nil {
			t.Fatal(err)
		}
		doc, _ := box.ParseDoc([]byte(w.config()))
		if got := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "extensions")))); got != "{}" {
			t.Errorf("interactive %v: extensions %s, want {}", interactive, got)
		}
		for _, id := range []string{"github", "opencode", "claude-code", "docker", "hindsight", "mise"} {
			if DefaultAdded(w.a.S.FS, w.p, id) {
				t.Errorf("interactive %v: defaults_added records %s", interactive, id)
			}
		}
		if len(w.prompt.Questions) != 0 || strings.Contains(w.out.String(), "added by default") {
			t.Errorf("interactive %v: asked %q, said:\n%s", interactive, w.prompt.Questions, w.out.String())
		}
	}
}

// The seed places a model under the chosen harness only, and the install says that harness's consent; with no harness
// it makes no extension for the model.
func TestTheSeedAddsOnlyTheChosenHarnessWithItsConsent(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	w := newAdminWorld(t)
	w.a.Box.Src, w.a.NonInteractive, w.a.NoDefaults = src, true, true
	w.a.Harness, w.a.SeedModel = "claude-code", "anthropic/claude-sonnet-5-5"
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	if err := w.a.extensions(w.a.file()); err != nil {
		t.Fatal(err)
	}
	doc, _ := box.ParseDoc([]byte(w.config()))
	if got := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "extensions")))); got != `{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}` {
		t.Errorf("extensions %s", got)
	}
	if out := w.out.String(); !strings.Contains(out, "   adds claude-code (") || !strings.Contains(out, "), with this consent:\n") ||
		strings.Contains(out, "opencode") {
		t.Errorf("no consent for the seed's harness:\n%s", out)
	}

	w = newAdminWorld(t)
	w.a.Box.Src, w.a.NonInteractive, w.a.NoDefaults = src, true, true
	w.a.Harness, w.a.SeedModel = "", "anthropic/claude-sonnet-5-5"
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	if err := w.a.extensions(w.a.file()); err != nil {
		t.Fatal(err)
	}
	doc, _ = box.ParseDoc([]byte(w.config()))
	if got := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "extensions")))); got != "{}" {
		t.Errorf("no harness: extensions %s", got)
	}
}

// --harness none with --model or --small-model is refused before anything runs: a model is the harness's option.
func TestAModelWithNoHarnessIsRefusedBeforeAnythingRuns(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--model", "--small-model"} {
		in, run, _ := installWorld(t)
		in.Src = src
		in.Opts.Harness = "none"
		if flag == "--model" {
			in.Opts.Model = "anthropic/claude-sonnet-5-5"
		} else {
			in.Opts.SmallModel = "anthropic/claude-haiku-5-5"
		}
		before := len(run.Calls())
		err := in.run()
		if err == nil || err.Error() != flag+": no harness is installed with --harness none, so no model can be set. Add one first with --harness claude-code or --harness opencode" {
			t.Fatalf("%s: %v", flag, err)
		}
		if calls := run.Calls()[before:]; len(calls) != 0 {
			t.Errorf("%s: ran %q", flag, calls)
		}
	}
}
