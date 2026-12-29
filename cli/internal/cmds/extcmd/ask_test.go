package extcmd

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// onTerminal: the run's standard input and error are a terminal's, typed the keys; answers are the prompts' (apply?).
func onTerminal(keys string, answers ...string) func(h *clitest.Harness) {
	return func(h *clitest.Harness) {
		h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader(keys)
		h.Prompt.Answers = answers
	}
}

// withManifest: id's installed record keeping its shipped manifest (what ext ops and the data verbs read).
func withManifest(t *testing.T, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "extensions", id, "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	return `"` + id + `": {"v": 3, "origin": "abox", "version": "1.0.0", "options_hash": "sha256:x", "status": "installed", "manifest": ` +
		string(data) + `}`
}

const (
	down = "\x1b[B"
	end  = "\x1b[F"
)

var escape = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escape.ReplaceAllString(drawn, "") }

// Each case draws one choice: a test's keys are read at once, so a second program would find none left (a terminal
// gives each its own).

// A verb not given its extension on a terminal offers the box's that fit it; the choice goes on as the word would.
func TestAVerbAsksForTheExtensionItWasNotGiven(t *testing.T) {
	t.Parallel()
	t.Run("add: abox's own, not installed nor in the config", func(t *testing.T) {
		w := newWorld(t) // opencode is in the config: the last offered is mise
		code, out, errOut := w.run(onTerminal(end+"\r", ""), "ext", "add")
		if code != 0 || !strings.Contains(out, "\nadded mise\n") || !strings.Contains(w.extensions(), `"mise"`) ||
			!strings.Contains(screen(errOut), "Which extension?  mise") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("remove: installed or in the config", func(t *testing.T) {
		w := newWorld(t)
		w.config(`{"docker": {}, "hindsight": {}}`)
		w.state = `{` + dockerInstalled + `, ` + memoryInstalled + `}`
		code, out, errOut := w.run(onTerminal(end+"\r", ""), "ext", "remove")
		if code != 0 || !strings.Contains(out, "\nremoved hindsight\n") || w.extensions() != `{"docker":{}}` {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("purge", func(t *testing.T) {
		w := newWorld(t)
		w.config(`{"docker": {}, "hindsight": {}}`)
		w.state = `{` + dockerInstalled + `, ` + memoryInstalled + `}`
		code, out, errOut := w.run(onTerminal(end+"\r", "n"), "ext", "purge")
		if code != 0 || !strings.Contains(out, "removing hindsight from ") || !strings.Contains(out, "nothing was purged. ") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("set: in the config", func(t *testing.T) {
		w := memoryAdded(t) // docker (no options), hindsight, opencode
		code, out, errOut := w.run(onTerminal("\r"), "ext", "set")
		if code != 2 || !strings.Contains(screen(errOut), "Which extension?  docker") || !strings.Contains(errOut, "docker has no options to set") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("set ID: its options in a form", func(t *testing.T) {
		w := memoryAdded(t)
		// the fields in order: llm.base_url, llm.model, llm.provider, llm.reasoning, ports.api, ports.ui
		code, out, errOut := w.run(onTerminal("\r\r\r\r\r"+"\x178891\r", ""), "ext", "set", "hindsight")
		if code != 0 || !strings.HasPrefix(out, "hindsight.ports.ui: 9999 -> 8891\n") || !strings.Contains(w.extensions(), `"ports":{"ui":8891}`) ||
			!strings.Contains(screen(errOut), "Options of hindsight") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
		// nothing changed: nothing planned or applied
		w.applies = nil
		code, out, _ = w.run(onTerminal("\r\r\r\r\r\r"), "ext", "set", "hindsight")
		if code != 0 || out != "nothing was changed, because hindsight's options already have these values\n" || len(w.applies) != 0 {
			t.Fatalf("unchanged: exit %d: %q", code, out)
		}
	})
	t.Run("update: an outside one installed", func(t *testing.T) {
		w := newWorld(t)
		w.installed()
		w.recorded()
		code, out, errOut := w.run(onTerminal("\r", ""), "ext", "update", "--from", fixtureV2(t))
		if code != 0 || !strings.Contains(out, "Outside extension outside-hello 1.0.0 -> 2.0.0") || !strings.Contains(out, "nothing was updated") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("ops: installed with operations", func(t *testing.T) {
		w := newWorld(t)
		w.state = `{` + dockerInstalled + `, ` + withManifest(t, "github") + `}`
		code, out, errOut := w.run(onTerminal("\r"), "ext", "ops")
		if code != 0 || !strings.Contains(out, "github.set_token") || !strings.Contains(screen(errOut), "Which extension?  github") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("restore: installed with a restore hook", func(t *testing.T) {
		w := newWorld(t)
		w.state = `{` + dockerInstalled + `, ` + withManifest(t, "hindsight") + `}`
		_, out, errOut := w.run(onTerminal("\r"), "ext", "restore")
		if !strings.Contains(screen(errOut), "Which extension?  hindsight") || !strings.Contains(out, "✗ hindsight's data were not restored") {
			t.Fatalf("%q %q", out, errOut)
		}
	})
	t.Run("restore ID: its archives, newest first", func(t *testing.T) {
		w := newWorld(t)
		w.state = `{` + dockerInstalled + `, ` + withManifest(t, "hindsight") + `}`
		own := filepath.Join(w.root, "var", "backups", "abox", "hindsight")
		for _, n := range []string{"hindsight-20261101T000000Z.tar.gz", "final-20261115T000000Z.tar.gz", "hindsight-20261201T000000Z.tar.gz"} {
			w.write(filepath.Join(own, n), "not a real archive")
		}
		_, out, errOut := w.run(onTerminal(down+down+"\r"), "ext", "restore", "hindsight")
		if !strings.Contains(screen(errOut), "Which archive?  hindsight-20261101T000000Z.tar.gz") {
			t.Fatalf("%q %q", out, errOut)
		}
	})
}

// Without a terminal (or with ABOX_NON_INTERACTIVE=1) a verb missing its word says its usage error, as it always did.
func TestWithoutATerminalAVerbKeepsItsUsageError(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.config(`{"docker": {}, "hindsight": {}}`)
	w.state = `{` + dockerInstalled + `, ` + withManifest(t, "hindsight") + `}`
	before := w.read(w.src)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"ext", "add"}, "ext add takes one extension's id, or --from SOURCE"},
		{[]string{"ext", "update"}, "ext update takes one extension's id"},
		{[]string{"ext", "set"}, "ext set takes an extension's id and at least one KEY=VALUE or --unset KEY"},
		{[]string{"ext", "set", "hindsight"}, "ext set takes an extension's id and at least one KEY=VALUE or --unset KEY"},
		{[]string{"ext", "remove"}, "ext remove takes one extension's id"},
		{[]string{"ext", "purge"}, "ext purge takes one extension's id"},
		{[]string{"ext", "ops"}, "ext ops takes one extension's id"},
		{[]string{"ext", "backup"}, "ext backup takes one extension's id"},
		{[]string{"ext", "restore"}, "ext restore takes one extension's id and at most one archive or folder"},
	} {
		for name, prepare := range map[string]func(h *clitest.Harness){
			"no terminal": nil,
			"non-interactive": func(h *clitest.Harness) {
				onTerminal("\r")(h)
				h.Env.Getenv = chained(h.Env.Getenv, "ABOX_NON_INTERACTIVE", "1")
			},
		} {
			code, out, errOut := w.run(prepare, c.args...)
			if code != 2 || !strings.Contains(errOut, "abox: "+c.want+"\nusage: ") || out != "" {
				t.Errorf("%s %v: exit %d %q %q", name, c.args, code, out, errOut)
			}
		}
	}
	if w.read(w.src) != before || len(w.applies) != 0 {
		t.Errorf("a refusal changed the config or applied")
	}
}

func chained(get func(string) string, key, value string) func(string) string {
	return func(k string) string {
		if k == key {
			return value
		}
		return get(k)
	}
}

// From a client, a verb missing its extension goes to the box's terminal (ssh -t), which asks; without a terminal here
// the usage error is this machine's, before any connection.
func TestAClientForwardsAVerbToAskOnTheBox(t *testing.T) {
	t.Parallel()
	h, reg := clientWorld(t, func(sys.Cmd) sys.Result { return sys.Result{} })
	if code := h.Run(reg, "-b", "prod", "ext", "add"); code != 2 || len(sshCalls(h, "")) != 0 ||
		!strings.Contains(h.Err.String(), "ext add takes one extension's id") {
		t.Fatalf("no terminal: exit %d %q, calls %q", code, h.Err.String(), h.Runner.Calls())
	}
	for _, args := range [][]string{{"ext", "add"}, {"ext", "set", "hindsight"}, {"ext", "update"}} {
		h, reg = clientWorld(t, func(sys.Cmd) sys.Result { return sys.Result{} })
		h.Env.InTTY, h.Env.ErrTTY = true, true
		if code := h.Run(reg, append([]string{"-b", "prod"}, args...)...); code != 0 {
			t.Fatalf("%v: exit %d %q", args, code, h.Err.String())
		}
		calls := sshCalls(h, strings.Join(args, " "))
		if len(calls) != 1 || !slices.Contains(calls[0].Cmd.Args, "-t") || !strings.HasSuffix(calls[0].Cmd.Describe(), strings.Join(args, " ")) {
			t.Errorf("%v: %+v", args, calls)
		}
	}
}
