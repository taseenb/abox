package ask_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ask"
)

// boxBlock: the context's <box> block.
func boxBlock(t *testing.T, text string) string {
	t.Helper()
	start, end := strings.Index(text, "<box>\n"), strings.Index(text, "</box>\n")
	if start < 0 || end < start {
		t.Fatalf("no box block:\n%s", text)
	}
	return text[start+len("<box>\n") : end]
}

// fillFacts: a box whose facts are past their bound (150 long repositories, a long doctor log, 120 extensions).
func fillFacts(t *testing.T, w *world) {
	t.Helper()
	owner := strings.Repeat("o", 39)
	var repos []map[string]any
	for i := range 150 {
		repos = append(repos, map[string]any{"slug": fmt.Sprintf("%s/%s%03d", owner, strings.Repeat("r", 97), i)})
	}
	cfg := map[string]any{"schema_version": 4, "admin_user": "tester", "repos": repos}
	cfgData, _ := json.Marshal(cfg)
	w.write("etc/abox/config.json", string(cfgData), 0o644)
	var log strings.Builder
	for i := range 60 {
		fmt.Fprintf(&log, "  [warn] check %02d — %s\n", i, strings.Repeat("the words of a long warning ", 12))
	}
	w.doctorLog("20261204T090000Z", log.String())
	var instance map[string]any
	data, err := os.ReadFile(filepath.Join(w.root, "etc", "abox", "instance.json"))
	if err != nil || json.Unmarshal(data, &instance) != nil {
		t.Fatalf("the instance: %v", err)
	}
	exts := instance["extensions"].(map[string]any)
	for i := range 120 {
		exts[fmt.Sprintf("ext-%s%03d", strings.Repeat("x", 25), i)] = map[string]any{"v": 3, "origin": "abox",
			"version": "1.0.0-" + strings.Repeat("rc.1-", 24), "status": "installed"}
	}
	data, _ = json.Marshal(instance)
	w.write("etc/abox/instance.json", string(data), 0o644)
}

// A list stops at 100 entries and says how many more; the box's facts stop at 32 KiB, on a whole line, and say so.
func TestTheBoxFactsAreBounded(t *testing.T) {
	w := newWorld(t)
	owner := strings.Repeat("o", 39)
	fillFacts(t, w)
	facts := boxBlock(t, w.build("q", false, nil))
	if !strings.HasSuffix(facts, "(the rest left out: too long)\n") || len(facts) > 32<<10+len("(the rest left out: too long)\n") {
		t.Errorf("the box's facts are %d bytes, ending %q", len(facts), facts[max(0, len(facts)-80):])
	}

	// lists alone (no long doctor log): the 100th repository, then how many more
	w.doctorLog("20261204T090000Z", "  [ok] fine\n")
	facts = boxBlock(t, w.build("q", false, nil))
	last := fmt.Sprintf("%s/%s%03d\n", owner, strings.Repeat("r", 97), 99)
	if !strings.Contains(facts, last) || strings.Contains(facts, fmt.Sprintf("%s%03d\n", strings.Repeat("r", 97), 100)) ||
		!strings.Contains(facts, "  (50 more repositories)\n") {
		t.Errorf("the repositories' list:\n%s", facts)
	}
}

// The doctor's log is read only through latest-doctor.log to a regular file in the log folder: a link elsewhere, or to
// something else, reads as no run.
func TestTheDoctorLogStaysInTheLogFolder(t *testing.T) {
	w := newWorld(t)
	link := filepath.Join(w.root, "var", "log", "abox", "latest-doctor.log")
	relink := func(target string) {
		t.Helper()
		_ = os.Remove(link)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	w.write("elsewhere/doctor-20261204T080000Z.log", "  [fail] elsewhere — read from outside the log folder\n", 0o644)
	relink(filepath.Join(w.root, "elsewhere", "doctor-20261204T080000Z.log"))
	if got := w.build("q", false, nil); !strings.Contains(got, "doctor: not run on this box yet") || strings.Contains(got, "elsewhere") {
		t.Errorf("a link out of the log folder was followed:\n%s", boxBlock(t, got))
	}
	dir := filepath.Join(w.root, "var", "log", "abox", "doctor-20261204T081000Z.log")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	relink(dir)
	if got := w.build("q", false, nil); !strings.Contains(got, "doctor: not run on this box yet") {
		t.Errorf("a folder read as the log:\n%s", boxBlock(t, got))
	}
}

// A word ending a sentence still counts: "manifest." is "manifest".
func TestAnExtensionWordEndingASentence(t *testing.T) {
	for _, q := range []string{"where does the manifest go.", "how do I write hooks..."} {
		if !ask.AboutExtensions(q) {
			t.Errorf("%q: not about extensions", q)
		}
	}
	_ = context.Background
}

// A box whose instance manifest is missing or refused still answers: its extensions are unknown, never a panic.
func TestAnUnreadableInstance(t *testing.T) {
	for name, body := range map[string]string{"missing": "", "refused": `{"schema": "abox/instance@1", "unknown_key": 1}`} {
		w := newWorld(t)
		path := filepath.Join(w.root, "etc", "abox", "instance.json")
		if body == "" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		} else {
			w.write("etc/abox/instance.json", body, 0o644)
		}
		facts := boxBlock(t, w.build("q", false, nil))
		if !strings.Contains(facts, "extensions: unknown (the instance manifest cannot be read)\n") {
			t.Errorf("%s:\n%s", name, facts)
		}
	}
}
