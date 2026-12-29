package adminfiles_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// promptRig: an admin's home and /etc/abox in temp folders; the clock moves a second each read.
type promptRig struct {
	t        *testing.T
	w        *adminfiles.PromptsWhere
	defaults map[string][]byte
	now      time.Time
}

func newPromptRig(t *testing.T) *promptRig {
	t.Helper()
	home, etc := t.TempDir(), t.TempDir()
	h := clitest.New(map[string]string{"USER": "tester"})
	r := &promptRig{t: t, now: time.Date(2026, 11, 19, 21, 30, 0, 0, time.UTC)}
	h.Env.Now = func() time.Time { r.now = r.now.Add(time.Second); return r.now }
	tree, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	r.w = &adminfiles.PromptsWhere{P: box.Paths{Etc: etc, Tree: tree}, Admin: sys.Admin{User: "tester", Home: home, File: filepath.Join(home, ".abox", "config.json")},
		Source: apply.PromptsSourceOf(home), Deployed: filepath.Join(etc, "prompts"), Tree: tree, Env: &h.Env.Env}
	if r.defaults, err = r.w.Defaults(); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *promptRig) put(dir, rel, text string) {
	r.t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *promptRig) states() map[string]adminfiles.Item {
	r.t.Helper()
	l, err := r.w.List()
	if err != nil {
		r.t.Fatal(err)
	}
	out := map[string]adminfiles.Item{}
	for _, it := range l.Prompts {
		out[it.Name] = it
	}
	return out
}

func (r *promptRig) hold(name string) *adminfiles.Held {
	r.t.Helper()
	h, err := r.w.Hold(context.Background(), name, adminfiles.Holder{})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(h.Release)
	return h
}

func TestTheStates(t *testing.T) {
	r := newPromptRig(t)
	for name, it := range r.states() {
		if it.State != adminfiles.StateDefault || !it.Applied {
			t.Errorf("%s: %+v", name, it)
		}
	}
	build := "Build {{ISSUE_JSON}}.\n"
	r.put(r.w.Source, "run/build.md", build)
	r.put(r.w.Source, "base/run/build.md", string(r.defaults["run/build"]))
	r.put(r.w.Source, "agent/lead.md", "You lead.\n")
	r.put(r.w.Source, "base/agent/lead.md", "an older default\n")
	r.put(r.w.Source, "agent/reviewer.md", "You review.\n")
	got := r.states()
	for name, want := range map[string]string{"run/build": adminfiles.StateYours, "agent/lead": adminfiles.StateChanged,
		"agent/reviewer": adminfiles.StateUnknown, "run/triage": adminfiles.StateDefault} {
		if got[name].State != want {
			t.Errorf("%s: %q, want %q", name, got[name].State, want)
		}
	}
	if got["run/build"].Applied || !got["run/triage"].Applied {
		t.Errorf("applied before a deploy: %+v %+v", got["run/build"], got["run/triage"])
	}
	r.put(r.w.Deployed, "run/build.md", build)
	r.put(r.w.Deployed, "base/run/build.md", string(r.defaults["run/build"]))
	if !r.states()["run/build"].Applied {
		t.Error("not applied after its deploy")
	}
	l, _ := r.w.List()
	if len(l.Prompts) != 7 || len(l.Problems) != 0 || len(l.Warnings) == 0 {
		t.Errorf("list: %d prompts, problems %q, warnings %q", len(l.Prompts), l.Problems, l.Warnings)
	}
}

func TestALinkInTheSourceIsRefused(t *testing.T) {
	r := newPromptRig(t)
	secret := filepath.Join(t.TempDir(), "secret")
	r.put(filepath.Dir(secret), "secret", "not yours\n")
	if err := os.MkdirAll(filepath.Join(r.w.Source, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(r.w.Source, "run", "build.md")); err != nil {
		t.Fatal(err)
	}
	l, err := r.w.List()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(l.Problems, "\n"), "run/build.md: only plain files and directories") {
		t.Errorf("problems: %q", l.Problems)
	}
	if _, err := r.w.Texts("run/build"); err == nil || strings.Contains(err.Error(), "not yours") {
		t.Errorf("texts: %v", err)
	}
	if err := os.RemoveAll(r.w.Source); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(secret), r.w.Source); err != nil {
		t.Fatal(err)
	}
	if l, _ := r.w.List(); !strings.Contains(strings.Join(l.Problems, "\n"), "must be a directory") {
		t.Errorf("a linked source: %q", l.Problems)
	}
}

func TestAChangeBacksUpAndPrunes(t *testing.T) {
	r := newPromptRig(t)
	h := r.hold("run/build")
	def := r.defaults["run/build"]
	for i := 0; i < 12; i++ {
		text := []byte("Build {{ISSUE_JSON}} " + string(rune('a'+i)) + "\n")
		if _, err := r.w.Change(h, adminfiles.Change{Name: "run/build", Override: text, Base: def}); err != nil {
			t.Fatal(err)
		}
	}
	if backups, _ := r.w.Backups("run/build"); len(backups) != 11 {
		t.Fatalf("a change pruned: %d backups", len(backups))
	}
	r.w.PruneBackups(h, "run/build")
	info, err := os.Stat(filepath.Join(r.w.Source, "run", "build.md"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the override: %v %v", info, err)
	}
	backups, err := r.w.Backups("run/build")
	if err != nil || len(backups) != adminfiles.BackupsKept {
		t.Fatalf("backups: %d %v", len(backups), err)
	}
	entries, _ := os.ReadDir(adminfiles.BackupDir(r.w.Admin.Home))
	if len(entries) != 2*adminfiles.BackupsKept {
		t.Errorf("%d files in the backups' folder", len(entries))
	}
	newest := backups[0]
	if !newest.Base {
		t.Errorf("newest: %+v", newest)
	}
	o, b, err := r.w.ReadBackup("run/build", newest.Stamp)
	if err != nil || string(o) != "Build {{ISSUE_JSON}} k\n" || string(b) != string(def) {
		t.Errorf("read back: %q %v", o, err)
	}
	if _, _, err := r.w.ReadBackup("run/build", "../config.json"); err == nil {
		t.Error("a path as a stamp")
	}
	if _, err := r.w.Backups("run/deploy"); err == nil {
		t.Error("backups of no prompt")
	}

	undo, err := r.w.Change(h, adminfiles.Change{Name: "run/build"})
	if err != nil {
		t.Fatal(err)
	}
	if r.states()["run/build"].State != adminfiles.StateDefault {
		t.Error("not reset")
	}
	undo()
	tx, err := r.w.Texts("run/build")
	if err != nil || string(tx.Override) != "Build {{ISSUE_JSON}} l\n" || string(tx.Base) != string(def) {
		t.Errorf("after the undo: %q %v", tx.Override, err)
	}
	hl := r.hold("agent/lead")
	undo, err = r.w.Change(hl, adminfiles.Change{Name: "agent/lead", Override: []byte("Mine.\n"), Base: r.defaults["agent/lead"]})
	if err != nil {
		t.Fatal(err)
	}
	undo()
	if r.states()["agent/lead"].State != adminfiles.StateDefault {
		t.Error("the first override stayed after its undo")
	}
	if b, _ := r.w.Backups("agent/lead"); len(b) != 0 {
		t.Errorf("a first override was backed up: %v", b)
	}
}

func TestThePromptsLock(t *testing.T) {
	r := newPromptRig(t)
	r.hold("run/build")
	_, err := r.w.Hold(context.Background(), "run/build", adminfiles.Holder{User: "tester", Via: "web"})
	var busy *adminfiles.BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("a second hold: %v", err)
	}
	if _, err := os.Stat(adminfiles.LockPath(r.w.Admin.Home, "prompts-run-build")); err != nil {
		t.Error(err)
	}
	r.hold("agent/lead")
	if _, err := r.w.Hold(context.Background(), "run/deploy", adminfiles.Holder{}); err == nil {
		t.Error("a lock of no prompt")
	}
}

func TestTheTexts(t *testing.T) {
	r := newPromptRig(t)
	tx, err := r.w.Texts("agent/triage")
	if err != nil || tx.Override != nil || string(tx.InForce()) != string(r.defaults["agent/triage"]) {
		t.Fatalf("default: %v", err)
	}
	if strings.HasPrefix(string(tx.Default), "---") {
		t.Error("an agent's default is its body")
	}
	r.put(r.w.Source, "agent/triage.md", "Mine.\n")
	if tx, _ := r.w.Texts("agent/triage"); string(tx.InForce()) != "Mine.\n" {
		t.Errorf("in force: %q", tx.InForce())
	}
	if _, err := r.w.Texts("agent/docs"); err == nil || !strings.Contains(err.Error(), "run/triage, run/build") {
		t.Errorf("no prompt: %v", err)
	}
}

func TestLineCountsAndDraftPath(t *testing.T) {
	for _, c := range []struct {
		before, after  string
		added, removed int
	}{
		{"a\nb\n", "a\nb\n", 0, 0},
		{"", "a\nb\n", 2, 0},
		{"a\nb\nc\n", "a\nx\nc\nd\n", 2, 1},
		{"a\nb\n", "", 0, 2},
		{"a", "a\n", 0, 0}, // a final newline alone is not a line (apply.TextLines)
	} {
		if a, r := adminfiles.LineCounts([]byte(c.before), []byte(c.after)); a != c.added || r != c.removed {
			t.Errorf("%q -> %q: +%d -%d, want +%d -%d", c.before, c.after, a, r, c.added, c.removed)
		}
	}
	if got := adminfiles.DraftPath("/home/tester", "agent/lead"); got != "/home/tester/.abox/drafts/prompts/agent-lead.md" {
		t.Errorf("draft %q", got)
	}
}
