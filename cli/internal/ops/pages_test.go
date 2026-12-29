package ops

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Every op a first-party page declares is its own extension's or one a page may ask.
func TestTheFirstPartyPagesAskReleasedOperations(t *testing.T) {
	t.Parallel()
	cat, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"), ext.OriginAbox)
	if problems != nil {
		t.Fatalf("the shipped catalog has problems:\n%s", strings.Join(problems, "\n"))
	}
	pages := 0
	for _, id := range cat.IDs() {
		m := cat[id]
		if !m.HasPage() {
			continue
		}
		pages++
		for _, name := range m.PageOps() {
			own, opName, isOp := ext.SplitOpName(name)
			if o, declared := m.Ops[opName]; isOp && own == id && (declared || !slices.Contains(CoreNamespaces(), id)) {
				if !declared || o.Callback {
					t.Errorf("%s's page asks %s, not one of its ops a page may ask", id, name)
				}
				continue
			}
			op, ok := Lookup(name)
			switch {
			case !ok || strings.HasPrefix(name, "test."):
				t.Errorf("%s's page asks %s, which the release has not", id, name)
			case ext.PageRefusal(m, ext.PageOp{Write: op.Write, Stream: op.Stream != nil, Callback: op.Callback, Harness: op.Harness, Subscription: op.Subscription, NoPage: op.NoPage, OwnHarness: op.OwnHarness}) != "":
				t.Errorf("%s's page asks %s, which a page may not", id, name)
			}
		}
	}
	if pages == 0 {
		t.Fatal("no first-party extension has a page: the test reads the wrong folder")
	}
}
