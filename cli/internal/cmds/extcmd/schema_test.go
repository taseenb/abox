package extcmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
)

func schemaRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, append([]string{"ext", "schema"}, args...)...)
	return code, h.Out.String(), h.Err.String()
}

func TestSchemaPrintsAndWrites(t *testing.T) {
	t.Parallel()
	code, out, errOut := schemaRun(t)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if want := ext.Schema(buildinfo.Version); out != string(want) {
		t.Fatalf("printed %d bytes, not ext.Schema(%s)", len(out), buildinfo.Version)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "extension.schema.json")
	code, out, errOut = schemaRun(t, "--out", file)
	if code != 0 || errOut != "" {
		t.Fatalf("--out: exit %d, stderr %q", code, errOut)
	}
	clitest.Golden(t, "schema-out.txt", strings.ReplaceAll(out, dir, "<DIR>"))
	data, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(data, ext.Schema(buildinfo.Version)) {
		t.Fatalf("the file is not the schema (%v)", err)
	}
}

func TestSchemaTakesNoArgument(t *testing.T) {
	t.Parallel()
	code, out, errOut := schemaRun(t, "extra")
	if code != 2 || out != "" || !strings.Contains(errOut, "ext schema takes no argument") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, _, errOut = schemaRun(t, "--out", filepath.Join(t.TempDir(), "no", "such", "dir", "s.json"))
	if code == 0 || !strings.Contains(errOut, "ext schema:") {
		t.Fatalf("a file that cannot be written: exit %d, stderr %q", code, errOut)
	}
}
