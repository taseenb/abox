package client

import (
	"bytes"
	"context"
	"github.com/taseenb/abox/cli/internal/render"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// a box hint left as it is: `sudo abox ` starting a word
var leftHint = regexp.MustCompile(`(^|[^A-Za-z0-9_/-])sudo abox `)

func boxHints(t *testing.T) []string {
	t.Helper()
	var lines []string
	for _, root := range []string{"../../..", "../../../testdata/golden"} { // cli/ and its goldens
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || d.Name() == "hints_test.go" || !(strings.HasSuffix(path, ".go") || strings.HasPrefix(path, "../../../testdata/golden")) {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, render.BoxHint) {
					lines = append(lines, line)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(lines) < 100 {
		t.Fatalf("only %d hint lines found: the walk missed the sources", len(lines))
	}
	return lines
}

func relay(in, to string, chunk int) string {
	var out bytes.Buffer
	w := render.NewHintWriter(&out, to)
	for b := []byte(in); len(b) > 0; {
		n := min(chunk, len(b))
		_, _ = w.Write(b[:n])
		b = b[n:]
	}
	_ = w.Close()
	return out.String()
}

func TestEveryBoxHintRelayedIsTheClientsCommand(t *testing.T) {
	for _, line := range boxHints(t) {
		hints := len(leftHint.FindAllString(line, -1))
		for _, c := range []struct {
			to    string
			chunk int
		}{{render.ClientHint("prod", false), 1 << 20}, {render.ClientHint("prod", true), 1 << 20}, {render.ClientHint("prod", false), 3}} {
			got := relay(line, c.to, c.chunk)
			if leftHint.MatchString(got) {
				t.Errorf("a box hint survived the relay:\n%s\n%s", line, got)
			}
			if hints == 0 {
				t.Fatalf("no hint found in %q", line)
			}
			if leftHint.ReplaceAllString(line, "${1}"+c.to) != got {
				t.Errorf("other text changed:\n%s\n%s", line, got)
			}
		}
	}
	for _, same := range []string{"pseudo abox x", "sudo aboxes", "visudo abox x", "sudo abo", "sudo abox"} {
		if got := relay(same, "abox -b prod ", 2); got != same {
			t.Errorf("%q became %q", same, got)
		}
	}
}

// Through a client a passthrough verb's hints name the client's command; --json is relayed unchanged.
func TestAPassthroughVerbsHintsNameTheClientsCommand(t *testing.T) {
	const said = "config changed; run: sudo abox config sync\n"
	short, err := os.MkdirTemp("/tmp", "abh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	reg, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"prod", "dev"} {
		if err := reg.Add(remote.Box{Name: name, Dest: "admin@" + name + ".example.com"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetDefault("dev"); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	Install(h.Env, remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)))
	cmds := cli.NewRegistry()
	cmds.Add(cli.Simple(cli.Spec{Path: []string{"hinted"}, Summary: "s", Where: cli.OnBox, Remote: cli.RemotePassthrough},
		func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
			_, _ = e.Out.Write([]byte(said))
			return nil, nil
		}))
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(said)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-b", "prod", "hinted"}, "config changed; run: abox -b prod config sync\n"},
		{[]string{"-b", "dev", "hinted"}, "config changed; run: abox config sync\n"},
		{[]string{"-b", "prod", "hinted", "--json"}, said},
	} {
		h.Out.Reset()
		if code := h.Run(cmds, c.args...); code != 0 || h.Out.String() != c.want {
			t.Errorf("%v: exit %d, %q, stderr %q", c.args, code, h.Out.String(), h.Err.String())
		}
	}
	// on the box itself (no box chosen): the box's own words
	onBox := clitest.New(map[string]string{"ABOX_ROOT": clitest.MakeBox(t, t.TempDir()), "XDG_CONFIG_HOME": t.TempDir(), "HOME": "/home/t", "USER": "t"})
	Install(onBox.Env, remote.NewClient(remote.NewResolver(onBox.Env.FS, onBox.Env.Getenv)))
	if code := onBox.Run(cmds, "hinted"); code != 0 || onBox.Out.String() != said || len(onBox.Runner.Calls()) != 0 {
		t.Errorf("on the box: exit %d, %q, stderr %q", code, onBox.Out.String(), onBox.Err.String())
	}
}
