package adminfiles

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/render"
)

func (l *ListPrompts) Human(w io.Writer, _ *render.Renderer) {
	tbl := render.Table{}
	tbl.Row("NAME", "STATE", "DESCRIPTION")
	yours := 0
	for _, p := range l.Prompts {
		state := p.State
		if p.State != StateDefault {
			yours++
		}
		if !p.Applied {
			state += " (not applied)"
		}
		tbl.Row(p.Name, state, p.Description)
	}
	_ = tbl.Write(w)
	if yours == 0 {
		fmt.Fprintf(w, "You have no prompts of your own in %s. Run sudo abox prompts edit NAME to start one from abox's default\n", l.Source)
	}
	if notApplied(l) {
		fmt.Fprintln(w, "Not applied yet. Run sudo abox config sync to deploy them")
	}
	if len(l.Problems) > 0 {
		fmt.Fprintf(w, "%s has problems. sudo abox config sync refuses it until they are fixed:\n", l.Source)
		for _, p := range l.Problems {
			fmt.Fprintf(w, "  %s\n", p)
		}
	}
	for _, warning := range l.Warnings {
		fmt.Fprintf(w, "warning: %s\n", warning)
	}
}

func notApplied(l *ListPrompts) bool {
	for _, p := range l.Prompts {
		if !p.Applied {
			return true
		}
	}
	return false
}

const (
	ShowInForce = "in force"
	ShowDefault = "default"
	ShowBase    = "base"
)

// Shown is a prompt's text: in force once applied, abox's default, or the override's base.
type Shown struct {
	Name  string `json:"name"`
	Which string `json:"which"`
	Text  string `json:"text"`
}

func (s *Shown) Human(w io.Writer, _ *render.Renderer) {
	_, _ = io.WriteString(w, s.Text)
	if s.Text != "" && !strings.HasSuffix(s.Text, "\n") {
		fmt.Fprintln(w)
	}
}

func (w *PromptsWhere) Show(name, which string) (*Shown, error) {
	t, err := w.Texts(name)
	if err != nil {
		return nil, err
	}
	var text []byte
	switch which {
	case ShowDefault:
		text = t.Default
	case ShowBase:
		if t.Base == nil {
			return nil, noBase(t, w)
		}
		text = t.Base
	default:
		which, text = ShowInForce, t.InForce()
	}
	return &Shown{Name: t.Prompt.Name, Which: which, Text: string(text)}, nil
}

func noBase(t *Texts, w *PromptsWhere) error {
	if t.Override == nil {
		return fmt.Errorf("%s is abox's default. You have no override in %s", t.Prompt.Name, w.Source)
	}
	return fmt.Errorf("%s has no base. Run sudo abox prompts keep %s to record abox's current default as its base", t.Prompt.Name, t.Prompt.Name)
}

type Diffed struct {
	Name   string   `json:"name"`
	Change bool     `json:"change"`
	From   string   `json:"from"`
	To     string   `json:"to"`
	Diff   []string `json:"diff"`
	Note   string   `json:"note,omitempty"`
}

func (d *Diffed) Human(w io.Writer, _ *render.Renderer) {
	if len(d.Diff) == 0 {
		fmt.Fprintln(w, d.Note)
		return
	}
	for _, l := range d.Diff {
		fmt.Fprintln(w, l)
	}
}

func (w *PromptsWhere) Diff(name string, change bool) (*Diffed, error) {
	t, err := w.Texts(name)
	if err != nil {
		return nil, err
	}
	n := t.Prompt.Name
	def := "abox's default of " + n
	out := &Diffed{Name: n, Change: change, Diff: []string{}}
	switch {
	case t.Override == nil:
		out.Note = fmt.Sprintf("%s is abox's default. You have no override in %s", n, w.Source)
	case !change:
		out.From, out.To = def, w.path(n)
		out.Diff = orEmpty(apply.UnifiedDiff(out.From, out.To, apply.TextLines(t.Default), apply.TextLines(t.Override)))
		out.Note = fmt.Sprintf("your %s is abox's default, word for word", n)
	case t.Base == nil:
		return nil, noBase(t, w)
	default:
		out.From, out.To = w.basePath(n), def
		out.Diff = orEmpty(apply.UnifiedDiff(out.From, out.To, apply.TextLines(t.Base), apply.TextLines(t.Default)))
		out.Note = fmt.Sprintf("abox's default of %s is the one you wrote yours against: nothing changed", n)
	}
	return out, nil
}

func orEmpty(lines []string) []string {
	if lines == nil {
		return []string{}
	}
	return lines
}

type BackupList struct {
	Name    string   `json:"name"`
	Dir     string   `json:"dir"`
	Backups []Backup `json:"backups"`
}

func (b *BackupList) Human(w io.Writer, _ *render.Renderer) {
	if len(b.Backups) == 0 {
		fmt.Fprintf(w, "no backups of %s. Each edit, keep, reset and restore keeps one in %s\n", b.Name, b.Dir)
		return
	}
	tbl := render.Table{}
	tbl.Row("STAMP", "BYTES", "BASE")
	for _, x := range b.Backups {
		base := "no"
		if x.Base {
			base = "yes"
		}
		tbl.Row(x.Stamp, fmt.Sprint(x.Bytes), base)
	}
	_ = tbl.Write(w)
	fmt.Fprintf(w, "abox prompts restore %s STAMP puts one back\n", b.Name)
}

func (w *PromptsWhere) BackupsOf(name string) (*BackupList, error) {
	backups, err := w.Backups(name)
	if err != nil {
		return nil, err
	}
	p, _ := prompt(name)
	return &BackupList{Name: p.Name, Dir: BackupDir(w.Admin.Home), Backups: backups}, nil
}

func LineCounts(before, after []byte) (added, removed int) {
	lines := apply.UnifiedDiff("a", "b", apply.TextLines(before), apply.TextLines(after))
	if len(lines) < 2 {
		return 0, 0
	}
	for _, l := range lines[2:] {
		switch {
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			removed++
		}
	}
	return added, removed
}

// DraftPath is where `abox prompts edit` keeps the text while edited, and after an apply that did not happen.
func DraftPath(home, name string) string {
	return filepath.Join(home, ".abox", "drafts", "prompts", strings.ReplaceAll(name, "/", "-")+".md")
}

func (w *PromptsWhere) ReadDraft(name string) ([]byte, error) {
	data, err := w.readRegular(DraftPath(w.Admin.Home, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}
