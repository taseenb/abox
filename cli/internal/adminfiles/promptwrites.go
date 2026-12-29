package adminfiles

import (
	"bytes"
	"fmt"
)

type Write struct {
	Change        Change
	Before, After []byte
}

func (x *Write) Counts() (added, removed int) { return LineCounts(x.Before, x.After) }

// Already is a write with nothing to do, in its words (the CLI says them, an operation refuses with them).
type Already struct{ Words string }

func (e *Already) Error() string { return e.Words }

func (t *Texts) Edit(text []byte) (*Write, error) {
	if bytes.Equal(text, t.InForce()) {
		return nil, &Already{Words: fmt.Sprintf("no change: %s is as it was", t.Prompt.Name)}
	}
	return &Write{Change: Change{Name: t.Prompt.Name, Override: text, Base: t.Default}, Before: t.InForce(), After: text}, nil
}

func (t *Texts) Reset() (*Write, error) {
	if t.Override == nil && t.Base == nil {
		return nil, &Already{Words: fmt.Sprintf("%s is abox's default already", t.Prompt.Name)}
	}
	return &Write{Change: Change{Name: t.Prompt.Name}, Before: t.InForce(), After: t.Default}, nil
}

// Keep records abox's current default as the override's base, text unchanged (Already when it is).
func (t *Texts) Keep() (*Write, error) {
	switch {
	case t.Override == nil:
		return nil, fmt.Errorf("%s is abox's default, so there is nothing of yours to keep", t.Prompt.Name)
	case t.Base != nil && bytes.Equal(t.Base, t.Default):
		return nil, &Already{Words: fmt.Sprintf("%s is written against abox's current default already", t.Prompt.Name)}
	}
	return &Write{Change: Change{Name: t.Prompt.Name, Override: t.Override, Base: t.Default}, Before: t.Override,
		After: t.Override}, nil
}

func (w *PromptsWhere) Restore(t *Texts, stamp string) (*Write, error) {
	override, base, err := w.ReadBackup(t.Prompt.Name, stamp)
	if err != nil {
		return nil, err
	}
	return &Write{Change: Change{Name: t.Prompt.Name, Override: override, Base: base}, Before: t.InForce(), After: override}, nil
}
