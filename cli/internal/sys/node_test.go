package sys_test

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func TestRunNodeGivesATemporaryFolderOfItsOwn(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	var tmp string
	run := &systest.FakeRunner{}
	run.On("tsx").Responds(func(c sys.Cmd) sys.Result {
		i := slices.IndexFunc(c.Env, func(kv string) bool { return strings.HasPrefix(kv, "TMPDIR=") })
		if i < 0 || !slices.Contains(c.Env, "TSX_DISABLE_CACHE=1") || c.Env[0] != "A=1" {
			t.Fatalf("env %v", c.Env)
		}
		tmp = strings.TrimPrefix(c.Env[i], "TMPDIR=")
		if info, err := os.Stat(tmp); err != nil || info.Mode() != fs.ModeDir|0o700 {
			t.Errorf("%s: %v %v", tmp, info, err)
		}
		return sys.Result{}
	})
	if _, err := sys.RunNode(context.Background(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: run}, sys.Cmd{Name: "tsx", Env: []string{"A=1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); tmp == "" || !os.IsNotExist(err) {
		t.Errorf("%q is left: %v", tmp, err)
	}

	t.Setenv("TMPDIR", tmp) // no folder can be made: nothing runs
	if _, err := sys.RunNode(context.Background(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: run}, sys.Cmd{Name: "tsx"}); err == nil || len(run.Recorded()) != 1 {
		t.Errorf("%v, %d calls", err, len(run.Recorded()))
	}
}
