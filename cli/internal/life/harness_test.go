package life

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The installer adds --harness ID or the release's default; none adds none; another id is refused.
func TestTheInstallsHarness(t *testing.T) {
	src := filepath.Join("..", "..", "..")
	if o, err := ParseInstallArgs([]string{"--harness", "opencode"}); err != nil || o.Harness != "opencode" {
		t.Fatalf("%v %+v", err, o)
	}
	for _, c := range []struct{ given, want, err string }{
		{"", "opencode", ""},
		{"opencode", "opencode", ""},
		{"none", "", ""},
		{"claude-code", "claude-code", ""},
		{"codex", "", "--harness codex: not one of the release's harnesses (claude-code, opencode, or none)"},
	} {
		in := &Install{S: sys.Session{FS: sys.OSFS{NoSync: true}, Getenv: func(string) string { return "" }}, Src: src,
			Opts: InstallOptions{Harness: c.given}, p: box.Paths{Root: t.TempDir()}}
		h, err := in.harness()
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%q: %v, want %q", c.given, err, c.err)
		case c.err == "" && (err != nil || h.id != c.want):
			t.Errorf("%q: %v %+v, want %q", c.given, err, h, c.want)
		case c.err == "" && c.want == "" && !strings.Contains(h.said(), "sudo abox ext add opencode"):
			t.Errorf("none: %q", h.said())
		}
	}
}

// An upgrade without --harness keeps the box's harness (claude-code, or none), not the release's default.
func TestTheInstallKeepsTheBoxsHarness(t *testing.T) {
	for _, c := range []struct{ config, given, want string }{
		{`{"extensions":{"claude-code":{}}}`, "", "claude-code"},
		{`{"extensions":{"claude-code":{}}}`, "opencode", "opencode"},
		{`{"extensions":{"github":{}}}`, "", ""},
		{`{"extensions":{"github":{}}}`, "opencode", "opencode"},
	} {
		root := t.TempDir()
		deployed := filepath.Join(root, "etc", "abox", "config.json")
		if err := os.MkdirAll(filepath.Dir(deployed), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(deployed, []byte(c.config), 0o644); err != nil {
			t.Fatal(err)
		}
		in := &Install{S: sys.Session{FS: sys.OSFS{NoSync: true}, Getenv: func(string) string { return "" }},
			Src: filepath.Join("..", "..", ".."), Opts: InstallOptions{Harness: c.given},
			p: box.Paths{Root: root, ConfigDeployed: deployed}}
		if h, err := in.harness(); err != nil || h.id != c.want {
			t.Errorf("%s, --harness %q: %v %+v, want %q", c.config, c.given, err, h, c.want)
		}
	}
}

// A release whose installer does not offer the box's harness (install.json's choices leave it out), or that lacks
// it, adds no default one beside it at an upgrade.
func TestAnUpgradeAddsNoHarnessBesideOneThatIsNoChoice(t *testing.T) {
	for _, c := range []struct {
		name string
		has  []string // the release's harnesses
		want string
	}{{"not offered", []string{"claude-code", "opencode"}, "claude-code"}, {"gone", []string{"opencode"}, ""}} {
		src, root := t.TempDir(), t.TempDir()
		for _, id := range c.has {
			if err := os.CopyFS(filepath.Join(src, "extensions", id), os.DirFS(filepath.Join("..", "..", "..", "extensions", id))); err != nil {
				t.Fatal(err)
			}
		}
		deployed := filepath.Join(root, "etc", "abox", "config.json")
		writeTestFile(t, filepath.Join(src, "extensions", ext.InstallFile), `{"harness":{"choices":["opencode"],"default":"opencode"}}`, 0o644)
		writeTestFile(t, deployed, `{"extensions":{"claude-code":{}}}`, 0o644)
		in := &Install{S: sys.Session{FS: sys.OSFS{NoSync: true}, Getenv: func(string) string { return "" }}, Src: src,
			p: box.Paths{Root: root, ConfigDeployed: deployed}}
		if h, err := in.harness(); err != nil || h.id != c.want || h.fellBack {
			t.Errorf("%s: %v %+v, want %q", c.name, err, h, c.want)
		}
	}
}

// A reinstall over the admin's configuration that an uninstall kept (no deployed copy) takes the harness it names, once
// the admin's home is known, and adds no release default beside it; --harness still wins.
func TestAReinstallKeepsTheKeptConfigurationsHarness(t *testing.T) {
	home := t.TempDir()
	kept := filepath.Join(home, ".abox", "config.json")
	if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte(`{"schema_version":4,"harness":"claude-code","extensions":{"claude-code":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ given, home, want string }{{"", "", "opencode"}, {"", home, "claude-code"}, {"opencode", home, "opencode"}} {
		root := t.TempDir()
		in := &Install{S: sys.Session{FS: sys.OSFS{NoSync: true}, Getenv: func(string) string { return "" }},
			Src: filepath.Join("..", "..", ".."), Opts: InstallOptions{Harness: c.given}, adminHome: c.home,
			p: box.Paths{Root: root, ConfigDeployed: filepath.Join(root, "etc", "abox", "config.json")}}
		if h, err := in.harness(); err != nil || h.id != c.want {
			t.Errorf("%q, home %q: %v %+v, want %q", c.given, c.home, err, h, c.want)
		}
	}
}

// The closing's Managed line is only for the harness that reads the admin's own files: a Claude Code box's has none.
func TestTheClosingsManagedLineIsLayerAsHarnesss(t *testing.T) {
	cat, problems := apply.Catalog(sys.OSFS{NoSync: true}, filepath.Join("..", "..", ".."), box.Paths{Root: t.TempDir()})
	if problems != nil {
		t.Fatal(problems)
	}
	if got := (&harnessState{id: "opencode", m: cat["opencode"]}).managed("/etc/abox"); got != "  Managed:  /etc/abox/opencode (root-owned OpenCode config)\n" {
		t.Errorf("OpenCode: %q", got)
	}
	for _, h := range []*harnessState{{id: "claude-code", m: cat["claude-code"]}, {}, nil} {
		if got := h.managed("/etc/abox"); got != "" {
			t.Errorf("%+v: %q", h, got)
		}
	}
}

// The installer's agentd and web units render before the configuration is deployed: the services' Box
// has the installer's harness, so a fresh box's units name it and the configuration's deploy does not rewrite them.
func TestTheInstallsServicesRenderWithItsHarness(t *testing.T) {
	for _, c := range []struct{ given, want string }{{"", "abox-opencode.service"}, {"claude-code", "abox-claude-code.service"},
		{"none", ""}} {
		in, _, _ := installWorld(t)
		in.Src, in.Opts.Harness = filepath.Join("..", "..", ".."), c.given
		if _, err := os.Stat(in.p.ConfigDeployed); err == nil {
			t.Fatalf("a configuration is deployed at %s", in.p.ConfigDeployed)
		}
		if got := in.services().Box.HarnessUnit(); got != c.want {
			t.Errorf("--harness %q: the units render with %q, want %q", c.given, got, c.want)
		}
	}
}

// With no harness the closing's line names what starts work, each of the catalog's harnesses, as the doctor's warning
// does.
func TestTheClosingsNoHarnessLineNamesEachHarness(t *testing.T) {
	for _, c := range []struct {
		h    *harnessState
		want string
	}{
		{&harnessState{def: "opencode", harnesses: []string{"claude-code", "opencode"}},
			"none (no work starts until you add one: sudo abox ext add claude-code or sudo abox ext add opencode)"},
		{&harnessState{def: "opencode"}, "none (no work starts until you add one: sudo abox ext add opencode)"},
		{nil, "none (no work starts until you add one: sudo abox ext add ID)"},
	} {
		if got := c.h.said(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.h, got, c.want)
		}
	}
}

// The box's last closing line names each harness to add, and with a harness and no repo host it names the repo host
// to add, never repos add, which cannot run without one.
func TestTheBoxsClosingNamesWhatToAdd(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		hs   *harnessState
		want string
	}{
		{&harnessState{def: "opencode", harnesses: []string{"claude-code", "opencode"}},
			"No harness is installed, so no work starts. Add one with sudo abox ext add claude-code or sudo abox ext add opencode\n"},
		{&harnessState{id: "opencode", m: &ext.Manifest{ID: "opencode", Name: "OpenCode"}},
			"This box has no repo host, so it stays on standby. Run sudo abox ext add github to add one.\n"},
	} {
		in, _, _ := installWorld(t)
		in.p.Tree, in.hs = src, c.hs
		for path, body := range map[string]string{in.p.Instance: "{}\n", in.p.ConfigDeployed: `{"extensions":{"opencode":{}}}` + "\n"} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		in.closing(ServiceAccount{Name: "abox"})
		out := in.S.Out.(*bytes.Buffer).String()
		if !strings.HasSuffix(out, c.want) || strings.Contains(out, "repos add") {
			t.Errorf("the closing:\n%s\nwant its last line %q", out, c.want)
		}
	}
}

// The installer's last check: with no harness it says nothing (the closing names the harness to add), with a
// harness and no model "no model is configured", with a model and no key the provider's id.
func TestTheLastCheckSaysWhatIsMissing(t *testing.T) {
	for _, c := range []struct{ config, want string }{
		{`{"extensions":{}}`, ""},
		{`{"extensions":{"opencode":{}}}`, "abox: warning: no model is configured, so no work starts. Set one with sudo abox model set default <provider/model>\n"},
		{`{"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`,
			"abox: warning: the default model's provider deepseek has no key, so no work starts. Add one with sudo abox provider login deepseek\n"},
	} {
		in, _, _ := installWorld(t)
		if err := os.MkdirAll(filepath.Dir(in.p.ConfigDeployed), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(in.p.ConfigDeployed, []byte(c.config+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := in.validateRest(); err != nil {
			t.Fatal(err)
		}
		if got := in.S.Out.(*bytes.Buffer).String(); !strings.Contains(got, c.want) || (c.want == "" && strings.Contains(got, "warning")) {
			t.Errorf("%s: %q, want %q", c.config, got, c.want)
		}
	}
}

// --harness ID,ID: the first is the default, the others are added beside it; an empty id, none in a list
// and an id twice are usage errors; an id that is no release harness is refused naming the release's.
func TestTheInstallTakesAListOfHarnesses(t *testing.T) {
	o, err := ParseInstallArgs([]string{"--harness", "opencode,claude-code", "--ext", "none"})
	if err != nil || o.Harness != "opencode" || strings.Join(o.Harnesses, " ") != "claude-code" || !o.NoDefaults ||
		strings.Join(o.exts(), " ") != "claude-code" {
		t.Fatalf("%v %+v", err, o)
	}
	if o, err := ParseInstallArgs([]string{"--harness", "claude-code"}); err != nil || o.Harness != "claude-code" || len(o.Harnesses) != 0 {
		t.Fatalf("one: %v %+v", err, o)
	}
	for list, want := range map[string]string{
		"opencode,":             "--harness takes ID or ID,ID, got 'opencode,'",
		"none,opencode":         "--harness none adds no harness, so it cannot go in a list with others",
		"opencode,opencode":     "--harness names opencode twice",
		"opencode,none":         "--harness none adds no harness",
		",claude-code,opencode": "--harness takes ID or ID,ID",
	} {
		if _, err := ParseInstallArgs([]string{"--harness", list}); err == nil || !errors.Is(err, ErrInstallUsage) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", list, err, want)
		}
	}
	in := &Install{S: sys.Session{FS: sys.OSFS{NoSync: true}, Getenv: func(string) string { return "" }}, Src: filepath.Join("..", "..", ".."),
		Opts: InstallOptions{Harness: "opencode", Harnesses: []string{"codex"}}, p: box.Paths{Root: t.TempDir()}}
	if _, err := in.harness(); err == nil || !strings.Contains(err.Error(), "--harness opencode,codex: codex is not one of the release's harnesses (claude-code, opencode)") {
		t.Errorf("codex: %v", err)
	}
}

// The last check names a harness added beside the default with no model: it runs nothing until model set --harness.
func TestTheLastCheckNamesAHarnessWithNoModel(t *testing.T) {
	for config, want := range map[string]bool{
		`{"harness":"opencode","extensions":{"claude-code":{},"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`:     true,
		`{"harness":"opencode","extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}},"opencode":{}}}`: false,
	} {
		in, _, _ := installWorld(t)
		in.Opts.Harnesses = []string{"claude-code"}
		if err := os.MkdirAll(filepath.Dir(in.p.ConfigDeployed), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(in.p.ConfigDeployed, []byte(config+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := in.validateRest(); err != nil {
			t.Fatal(err)
		}
		line := "has no model, so it runs nothing. Set one with sudo abox model set --harness claude-code default <provider/model>"
		if got := in.S.Out.(*bytes.Buffer).String(); strings.Contains(got, line) != want {
			t.Errorf("%s: %q", config, got)
		}
	}
}

// The last check looks at every harness the configuration holds, not only those this run added: a missing model, a
// missing key, a sign-in.
func TestTheLastCheckLooksAtEveryHarness(t *testing.T) {
	for config, want := range map[string]string{
		`{"harness":"claude-code","extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}},"opencode":{}}}`: "OpenCode has no model, so it runs nothing. " +
			"Set one with sudo abox model set --harness opencode default <provider/model>",
		`{"harness":"claude-code","extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}},"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`: "OpenCode's default model's " +
			"provider deepseek has no key, so its runs do not start. Add one with sudo abox provider login deepseek",
		// the default runs the same provider on its sign-in: its line names no missing key
		`{"harness":"claude-code","extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}},"opencode":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`: "OpenCode's default model's " +
			"provider anthropic has no key, so its runs do not start. Add one with sudo abox provider login anthropic",
		`{"harness":"opencode","extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}},"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`: "Claude runs its models on its own sign-in",
	} {
		in, _, _ := installWorld(t)
		in.p.Tree = filepath.Join("..", "..", "..")
		writeTestFile(t, in.p.ConfigDeployed, config+"\n", 0o644)
		if err := in.validateRest(); err != nil {
			t.Fatal(err)
		}
		if got := in.S.Out.(*bytes.Buffer).String(); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", config, got, want)
		}
	}
}
