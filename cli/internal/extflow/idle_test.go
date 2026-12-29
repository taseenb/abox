package extflow

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// `ext status` of a harness at rest: its service is "idle (starts on use)", which is no problem; systemd alone is
// asked.
func TestExtStatusSaysAnIdleHarness(t *testing.T) {
	root := t.TempDir()
	p, err := box.PathsFromEnv(func(k string) string { return map[string]string{"ABOX_ROOT": root}[k] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../../extensions/opencode/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p.Instance), 0o755); err != nil {
		t.Fatal(err)
	}
	instance := `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox","uid":1001,"group":"abox","home":"/home/abox"},` +
		`"extensions":{"opencode":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","manifest":` + compact.String() + `}}}`
	if err := os.WriteFile(p.Instance, []byte(instance), 0o644); err != nil {
		t.Fatal(err)
	}
	service, socket := "inactive", "active"
	run := &systest.FakeRunner{}
	run.On("systemctl", "is-active", "abox-opencode.service").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(service + "\n"), ExitCode: map[bool]int{true: 0, false: 3}[service == "active"]}
	})
	run.On("systemctl", "show").Responds(func(c sys.Cmd) sys.Result {
		return systest.ShowStates(c, func(u string) (string, string) {
			return map[bool]string{true: socket, false: service}[strings.HasSuffix(u, ".socket")], "static"
		})
	})
	b := &apply.Box{S: sys.Session{FS: sys.OSFS{NoSync: true}, Runner: run}, P: p}
	if u := unitOf(context.Background(), b, "abox-opencode.service"); u.State != "inactive" || !u.Idle || u.Words() != "idle (starts on use)" {
		t.Errorf("an idle harness: %+v", u)
	}
	socket = "inactive"
	if u := unitOf(context.Background(), b, "abox-opencode.service"); u.Idle || u.Words() != "inactive" {
		t.Errorf("an inactive harness whose socket is down: %+v", u)
	}
	service = "active"
	if u := unitOf(context.Background(), b, "abox-opencode.service"); u.Idle || u.Words() != "active" {
		t.Errorf("a running harness: %+v", u)
	}
}
