package daemon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/daemon"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	daemon.Register(reg)
	return reg
}

func box(t *testing.T, prefix string) string {
	t.Helper()
	root := t.TempDir()
	etc := filepath.Join(root, "etc", "abox")
	if err := os.MkdirAll(etc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "instance.json"), []byte(`{"schema":"abox/instance@1","schema_version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	config := `{"schema_version":4}`
	if prefix != "" {
		config = `{"schema_version":4,"mentions":{"prefix":` + prefix + `}}`
	}
	if err := os.WriteFile(filepath.Join(etc, "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func run(t *testing.T, root string, vars map[string]string, args ...string) (int, string, string) {
	t.Helper()
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"}
	for k, v := range vars {
		env[k] = v
	}
	h := clitest.New(env)
	code := h.Run(registry(), args...)
	return code, strings.ReplaceAll(h.Out.String(), root, "<ROOT>"), strings.ReplaceAll(h.Err.String(), root, "<ROOT>")
}

const onSays = "The box is on standby: it starts no new work, and the running tasks go on.\n" +
	"A task running keeps working, and spending, with no budget check and nothing delivered until\n" +
	"`sudo abox standby off`. To end it, `sudo abox stop TASK` (the tasks are in `sudo abox tasks`).\n" +
	"agentd acts on a stop at its next tick, even on standby.\n"

func TestStandbyOnOffAndShow(t *testing.T) {
	root := box(t, "")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"standby"}, "The box is not on standby: it takes new work.\n"},
		{[]string{"standby", "on"}, onSays},
		{[]string{"standby"}, "The box is on standby: it starts no new work, and the running tasks go on.\nTo end it, `sudo abox standby off`.\n"},
		{[]string{"standby", "on"}, onSays},
		{[]string{"standby", "off"}, "The box takes new work again.\n"},
		{[]string{"standby", "off"}, "The box takes new work again.\n"},
		{[]string{"standby"}, "The box is not on standby: it takes new work.\n"},
	} {
		if code, out, errOut := run(t, root, nil, c.args...); code != 0 || out != c.want || errOut != "" {
			t.Errorf("%v: exit %d stdout %q stderr %q\nwant %q", c.args, code, out, errOut, c.want)
		}
	}
	if code, out, errOut := run(t, root, nil, "standby", "maybe"); code != 2 || out != "" || !strings.Contains(errOut, "standby takes on, off or skip") {
		t.Errorf("a wrong word: %d %q %q", code, out, errOut)
	}
}

func TestStandbyIsAnEmptyFileEveryoneMayRead(t *testing.T) {
	root := box(t, "")
	if code, _, errOut := run(t, root, nil, "standby", "on"); code != 0 {
		t.Fatal(errOut)
	}
	info, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%o %d", info.Mode().Perm(), info.Size()); got != "644 0" {
		t.Fatalf("STANDBY is %q (mode, size), want 644 0", got)
	}
}

func TestStandbyNeedsRootAndAnInstalledBox(t *testing.T) {
	root := box(t, "")
	for _, args := range [][]string{{"standby", "on"}, {"standby", "off"}, {"standby"}} {
		h := clitest.New(map[string]string{"ABOX_ROOT": root})
		if code := h.Run(registry(), args...); code != 1 || !strings.Contains(h.Err.String(), "this needs root") {
			t.Fatalf("%v, not root: %d %q", args, code, h.Err.String())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); err == nil {
		t.Fatal("not root made a STANDBY file")
	}
	empty := t.TempDir()
	if code, _, errOut := run(t, empty, nil, "standby", "off"); code != 1 || !strings.Contains(errOut, `"standby" runs on a box. Run abox -b BOX standby`) {
		t.Fatalf("not a box: %d %q", code, errOut)
	}
	if err := os.MkdirAll(filepath.Join(empty, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(empty, "etc", "abox", "instance.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, empty, nil, "standby", "on"); code != 1 || !strings.Contains(errOut, "abox is not installed (no valid <ROOT>/etc/abox/instance.json)") {
		t.Fatalf("not installed: %d %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(empty, "etc", "abox", "STANDBY")); err == nil {
		t.Fatal("a box that is not installed got a STANDBY file")
	}
}

func TestStandbyJSONIsOneObject(t *testing.T) {
	root := box(t, "")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"standby", "on", "--json"}, `\{"standby":true,"file":"<ROOT>/etc/abox/STANDBY","since":"[0-9T:-]+Z"\}`},
		{[]string{"standby", "--json"}, `\{"standby":true,"file":"<ROOT>/etc/abox/STANDBY","since":"[0-9T:-]+Z"\}`},
		{[]string{"standby", "off", "--json"}, `\{"standby":false,"file":"<ROOT>/etc/abox/STANDBY","since":"[0-9T:-]+Z"\}`},
		{[]string{"standby", "--json"}, `\{"standby":false,"file":"<ROOT>/etc/abox/STANDBY"\}`},
	} {
		if code, out, _ := run(t, root, nil, c.args...); code != 0 || !regexp.MustCompile("^"+c.want+"\n$").MatchString(out) {
			t.Fatalf("%v: %d %q", c.args, code, out)
		}
	}
}

func TestStandbyNamesTheTasksRunning(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   string
	}{
		{`{"state":"running","runs":[{"source":"github","thread":"o/a#1","repo":"o/a"},{"source":"github","thread":"o/b#2","repo":"o/b"}]}`, "The 2 tasks running keep working, and spending"},
		{`{"state":"running","runs":[{"source":"github","thread":"o/a#1","repo":"o/a"}]}`, "A task running keeps working"},
		// agentd waiting (the model's server) or on standby still lists its runs: they still run
		{`{"state":"waiting","runs":[{"source":"github","thread":"o/a#1","repo":"o/a","phase":"coding"},{"source":"github","thread":"o/b#2","repo":"o/b","phase":"coding"},{"source":"github","thread":"o/c#3","repo":"o/c","phase":"waiting"}]}`, "The 2 tasks running"},
		{`{"state":"paused","runs":[{"source":"github","thread":"o/a#1","repo":"o/a","phase":"coding"},{"source":"github","thread":"o/b#2","repo":"o/b","phase":"review"}]}`, "The 2 tasks running"},
		{`{"state":"idle","runs":[]}`, "A task running keeps working"},
		{`{not json`, "A task running keeps working"},
	} {
		root := box(t, "")
		dir := filepath.Join(root, "home", "abox", ".local", "state", "abox")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(tc.status), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := run(t, root, nil, "standby", "on")
		if code != 0 || !strings.Contains(out, tc.want) {
			t.Errorf("status %s: exit %d, %q %q", tc.status, code, out, errOut)
		}
	}
}
