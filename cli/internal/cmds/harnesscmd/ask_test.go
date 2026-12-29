package harnesscmd_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

var escape = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escape.ReplaceAllString(drawn, "") }

// onTerminal: the run's standard input and error are a terminal's, typed keys (one program's: a test's keys are read at
// once, so each case draws one choice or one form).
func onTerminal(h *clitest.Harness, keys string) {
	h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader(keys)
}

// harness files new/edit/remove ask for the kind (edit: a one-file kind too) and the name (new: typed, checked as KindAndName
// checks it; edit and remove: among the kind's pieces).
func TestTheFilesVerbsAskForTheKindAndTheName(t *testing.T) {
	w := newFilesWorld(t)
	onTerminal(w.h, "Bad Name\x17\x17hello\r") // a bad name is refused under the field, then a good one
	code, _, errOut := w.run("harness", "files", "new", "note")
	if data, _ := os.ReadFile(filepath.Join(w.src, "notes", "hello.md")); code != 0 || !strings.Contains(screen(errOut), "A new note") ||
		!strings.Contains(string(data), "title: hello") {
		t.Fatalf("new: exit %d %q", code, errOut)
	}
	w.write(filepath.Join(w.src, "notes", "second.md"), "---\ntitle: second\n---\n")
	w.h.Prompt.Answers = []string{"y"}
	onTerminal(w.h, "\x1b[B\r") // the second note: second
	code, out, errOut := w.run("harness", "files", "remove", "note")
	if _, err := os.Stat(filepath.Join(w.src, "notes", "second.md")); code != 0 || err == nil || !strings.Contains(screen(errOut), "Which note?  second") ||
		!strings.Contains(out, "removed note second") {
		t.Fatalf("remove: exit %d %q %q", code, out, errOut)
	}
	opened := ""
	w.edits = []func(string){func(p string) { opened = p; w.write(p, "# the index\n") }}
	onTerminal(w.h, "\r") // the first kind: index, one file
	code, _, errOut = w.run("harness", "files", "edit")
	if code != 0 || !strings.Contains(screen(errOut), "Which kind?  index") || filepath.Base(opened) != "index.md" {
		t.Fatalf("edit: exit %d %q %q", code, opened, errOut)
	}
	// without a terminal each keeps its usage error
	w.h.Env.InTTY = false
	if code, _, errOut := w.run("harness", "files", "new"); code != 2 || !strings.Contains(errOut, "abox: harness files new takes note NAME") {
		t.Errorf("no terminal: exit %d %q", code, errOut)
	}
}
