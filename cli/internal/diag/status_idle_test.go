package diag_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/diag"
)

// recordOnUse: the box's OpenCode record carries its release manifest, so its service starts on use, and
// its socket unit is written.
func (w *world) recordOnUse() {
	w.t.Helper()
	data, err := os.ReadFile("../../../extensions/opencode/extension.json")
	if err != nil {
		w.t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		w.t.Fatal(err)
	}
	path := filepath.Join(w.root, "etc", "abox", "instance.json")
	in, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	rec := `"extensions":{"opencode":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","manifest":` + compact.String() + `},`
	w.write("etc/abox/instance.json", strings.Replace(string(in), `"extensions":{`, rec, 1), 0o644)
	w.write("etc/systemd/system/abox-opencode-agent-harness-1.socket", "[Unit]\n", 0o644)
}

// An idle harness: status says "idle (starts on use)" and sees no problem; inactive with its socket down,
// nothing would start it, and status says so.
func TestStatusSaysAnIdleHarness(t *testing.T) {
	w := newWorld(t)
	w.recordOnUse()
	w.down["abox-opencode.service"] = true
	if got := w.report().Text; !strings.Contains(got, "  abox-opencode.service      idle (starts on use)\n") {
		t.Errorf("an idle harness's row:\n%s", got)
	}
	data := w.collect()
	if u := data.Units[0]; u.Name != "abox-opencode.service" || u.State != "inactive" || !u.Idle {
		t.Errorf("its unit: %+v", u)
	}
	if got := diag.Render(data, nil).Text; strings.Contains(got, "abox-opencode.service is") {
		t.Errorf("an idle harness is a problem:\n%s", got)
	}
	w.down["abox-opencode-agent-harness-1.socket"] = true
	data = w.collect()
	if u := data.Units[0]; u.Idle {
		t.Errorf("a harness whose socket is down is idle: %+v", u)
	}
	if got := diag.Render(data, nil).Text; !strings.Contains(got, "abox-opencode.service is inactive") {
		t.Errorf("an inactive harness whose socket is down is no problem:\n%s", got)
	}
}
