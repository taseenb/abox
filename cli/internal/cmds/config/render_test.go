package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/config"
	"github.com/taseenb/abox/cli/internal/sys"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	config.Register(reg, nil)
	return reg
}

func fixture(t *testing.T, name, root string) []byte {
	t.Helper()
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", name))
	if err != nil {
		t.Fatal(err)
	}
	return []byte(strings.ReplaceAll(string(data), "<ROOT>", root))
}

// A refused configuration never reaches the render: the recording's lines are the check's.
func TestARefusedConfigurationIsTheRecordedOne(t *testing.T) {
	dir := t.TempDir()
	admin := filepath.Join(dir, "render-invalid.json")
	if err := os.WriteFile(admin, fixture(t, "render-invalid.json", dir), 0o600); err != nil {
		t.Fatal(err)
	}
	want := clitest.LoadBoxCase(t, "opencode/invalid")
	_, lines := apply.CheckConfigFile(sys.OSFS{NoSync: true}, admin)
	wantErr := strings.ReplaceAll(want.Stderr, "<OUT>/fixtures/config/render-invalid.json", admin)
	if lines == nil || want.Exit != 1 || strings.Join(lines, "\n")+"\n" != wantErr {
		t.Errorf("lines %q, recorded %q (exit %d)", lines, wantErr, want.Exit)
	}
}
