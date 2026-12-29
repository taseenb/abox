package pushcmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// keysOnceShown: the keys, typed once the terminal shows every text (or after ten seconds, for the test to say so).
type keysOnceShown struct {
	out   *clitest.Buffer
	texts []string
	keys  string
	sent  bool
}

func (k *keysOnceShown) Read(p []byte) (int, error) {
	if k.sent {
		return 0, io.EOF
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		shown := ansi.Strip(k.out.String())
		if !slices.ContainsFunc(k.texts, func(text string) bool { return !strings.Contains(shown, text) }) {
			break
		}
	}
	k.sent = true
	return copy(p, k.keys), nil
}

// Push's picker on the box fills each row's note as the session picker does (cli.UnitNote): an opened folder's branch
// and changes, read as the person, and "not opened yet".
func TestPushsPickerFillsItsNotes(t *testing.T) {
	two := `{"schema_version": 4, "repos": [{"slug": "acme/web"}, {"slug": "solo/tool"}]}` + "\n"
	root := clitest.MakeBox(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(two), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Env.IsRoot = func() bool { return true }
	p, err := h.Env.BoxPaths(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	dev := box.DevAccountOf(p, nil, nil)
	if err := os.MkdirAll(dev.Work()+"/acme__web", 0o750); err != nil {
		t.Fatal(err)
	}
	h.Runner.On("systemctl").Exits(1)
	h.Runner.On("runuser").Responds(func(c sys.Cmd) sys.Result {
		if c.Args[0] != "-u" || c.Args[1] != dev.User || c.Timeout != cli.NoteBound || !c.NewSession ||
			c.Args[slices.Index(c.Args, "-C")+1] != dev.Work()+"/acme__web" {
			return sys.Result{ExitCode: 9}
		}
		return sys.Result{Stdout: []byte("## main...origin/main\n M a.go\n?? b.go\n")}
	})
	h.Env.InTTY, h.Env.ErrTTY, h.Env.TermErr = true, true, &h.Err
	h.Env.In = &keysOnceShown{out: &h.Err, texts: []string{"main · 2 changed files", "not opened yet"}, keys: "tool\r"}
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, "push", "-m", "Fix it")
	shown := ansi.Strip(h.Out.String() + h.Err.String())
	if code != 1 || !strings.Contains(shown, "main · 2 changed files") || !strings.Contains(shown, "not opened yet") ||
		!strings.Contains(shown, "Which project or repository to push?  solo/tool") {
		t.Fatalf("the picker: %d\n%s", code, shown)
	}
}
