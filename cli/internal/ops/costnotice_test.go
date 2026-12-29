package ops

import (
	"path/filepath"
	"strings"
	"testing"
)

// model.show's cost_notice names each installed extension with a model, absent without one.
func TestModelShowSaysWhatAnExtensionsModelSpendsIsNotCounted(t *testing.T) {
	t.Parallel()
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	w := newModelWorldWith(t, map[string]string{"ABOX_SRC": src}, nil)
	w.installed(`"mise":{"v":3,"origin":"abox","version":"1.0.0","status":"installed"}`)
	if a, line := w.ask("model.show", `null`); !a.OK || strings.Contains(line, "cost_notice") {
		t.Errorf("no extension with a model: %s", line)
	}
	w.installed(`"hindsight":{"v":3,"origin":"abox","version":"2.0.0","status":"installed"}`)
	if a, line := w.ask("model.show", `null`); !a.OK || !strings.Contains(line, `"cost_notice":"Memory costs are not included in the totals."`) {
		t.Errorf("an installed extension with a model: %s", line)
	}
}
