package creds

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A part-way answer reports what landed: the credential sealed before the options' write failed.
func TestAnOpsEffectsReportWhatLandedOnAFailure(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	manifest := `{"id":"x","version":"1.0.0","name":"X","description":"An op's effects.",` +
		`"options":{"mode":{"type":"string","default":"off","description":"A mode."}},` +
		`"credentials":{"x_key":{"supplied":true}}}`
	inst := `{"schema":"abox/instance@1","schema_version":1,"extensions":{"x":{"v":` + strconv.Itoa(ext.RecordVersion) +
		`,"origin":"catalog","version":"1.0.0","status":"installed","manifest":` + manifest + `}}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "instance.json"), []byte(inst), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Runner.On("systemd-creds", "has-tpm2").Exits(1)
	h.Runner.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600)
		return sys.Result{}
	})
	h.Runner.On("systemctl").Exits(1)
	w, err := Open(context.Background(), &h.Env.Env)
	if err != nil {
		t.Fatal(err)
	}
	sealed, set, err := w.OpEffects("x", map[string]secret.Secret{"x_key": secret.FromString("v")}, map[string]any{"mode": "on"})
	if err == nil || !slices.Equal(sealed, []string{"x_key"}) || len(set) != 0 {
		t.Fatalf("sealed %q set %q err %v: want x_key sealed, nothing set, an error", sealed, set, err)
	}
}
