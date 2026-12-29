package ext

import (
	"strings"
	"testing"
)

// Two harnesses claiming one alias are refused.
func TestTwoHarnessesOnOneAliasAreRefused(t *testing.T) {
	h := func(id, alias string) *Manifest {
		return &Manifest{ID: id, Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {Alias: alias}}}
	}
	cat := Catalog{"one": h("one", "same"), "two": h("two", "same"), "three": h("three", "other")}
	got := strings.Join(cat.checkHarnessIDs([]string{"one", "two", "three"}), "\n")
	if !strings.Contains(got, "harnesses one and two both claim the alias same") || strings.Contains(got, "other") {
		t.Errorf("problems:\n%s", got)
	}
	if p := (Catalog{"one": h("one", "a"), "two": h("two", "b")}).checkHarnessIDs([]string{"one", "two"}); p != nil {
		t.Errorf("distinct aliases: %v", p)
	}
}

// An alias that is another harness's id is refused (the command table would resolve the word to two harnesses); a
// harness's alias may be its own id.
func TestAnAliasThatIsAnotherHarnesssIDIsRefused(t *testing.T) {
	h := func(id, alias string) *Manifest {
		return &Manifest{ID: id, Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {Alias: alias}}}
	}
	cat := Catalog{"one": h("one", ""), "two": h("two", "one"), "three": h("three", "three")}
	got := strings.Join(cat.checkHarnessIDs([]string{"one", "two", "three"}), "\n")
	if !strings.Contains(got, "the alias one of harness two is harness one's id") || strings.Contains(got, "three") {
		t.Errorf("problems:\n%s", got)
	}
}
