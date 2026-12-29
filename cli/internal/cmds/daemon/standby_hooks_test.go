//go:build aboxtesthooks

package daemon_test

// The tests that serve a fake agentd through ops.SetControlSocket, a hook of the test build only.

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ops"
)

// agentd serves the control socket: each request's body is kept, answer is the reply.
func agentd(t *testing.T, answer string) *[]string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		sent = append(sent, string(data))
		_, _ = io.WriteString(w, answer)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	t.Cleanup(ops.SetControlSocket(socket))
	return &sent
}

// onStandbyFor: a box on standby since d before the harness's clock.
func onStandbyFor(t *testing.T, d time.Duration) string {
	t.Helper()
	root := box(t, "")
	file := filepath.Join(root, "etc", "abox", "STANDBY")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	began := clitest.Now.Add(-d)
	if err := os.Chtimes(file, began, began); err != nil {
		t.Fatal(err)
	}
	return root
}

// asked runs args with answers typed at the question: the exit, the output, the error's and the questions asked.
func asked(t *testing.T, root string, answers []string, args ...string) (int, string, string, []string) {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Prompt.Answers = answers
	code := h.Run(registry(), args...)
	return code, strings.ReplaceAll(h.Out.String(), root, "<ROOT>"), strings.ReplaceAll(h.Err.String(), root, "<ROOT>"), h.Prompt.Questions
}

const (
	skipAnswer = `{"answer":"done","skipped":[{"source":"github","at":"2026-11-10T07:00:00.000Z"},{"source":"mail"}]}`
	skipSays   = "Skipped the backlog: every source reads from now.\n  github: its last read was 5 h ago\n" +
		"  mail: its last read's time is not known\n"
	offSays  = "The box takes new work again.\n"
	question = "The box was on standby for 5 h. Read the comments made meanwhile, or skip them? [read/skip] "
)

// Under an hour on standby, off asks nothing; past one it asks, a flag answers, and with no terminal or with --json
// nothing changes.
func TestStandbyOffAsksPastAnHour(t *testing.T) {
	sent := agentd(t, skipAnswer)
	root := onStandbyFor(t, 40*time.Minute)
	if code, out, errOut, q := asked(t, root, nil, "standby", "off"); code != 0 || out != offSays || len(q) != 0 {
		t.Fatalf("under an hour: %d %q %q %q", code, out, errOut, q)
	}
	for _, c := range []struct {
		name    string
		answers []string
		args    []string
		want    string
		asks    bool
		skips   bool
	}{
		{"read typed", []string{"read"}, nil, offSays, true, false},
		{"skip typed", []string{" Skip "}, nil, skipSays + offSays, true, true},
		{"--read", nil, []string{"--read"}, offSays, false, false},
		{"--skip", nil, []string{"--skip"}, skipSays + offSays, false, true},
	} {
		*sent = nil
		root := onStandbyFor(t, 5*time.Hour+10*time.Minute)
		code, out, errOut, q := asked(t, root, c.answers, append([]string{"standby", "off"}, c.args...)...)
		if code != 0 || out != c.want || (len(q) == 1) != c.asks || (c.asks && q[0] != question) {
			t.Errorf("%s: %d %q %q %q", c.name, code, out, errOut, q)
		}
		if want := map[bool]int{true: 1, false: 0}[c.skips]; len(*sent) != want || (c.skips && (*sent)[0] != `{"verb":"skip","via":"cli"}`) {
			t.Errorf("%s: agentd got %q", c.name, *sent)
		}
		if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); err == nil {
			t.Errorf("%s: still on standby", c.name)
		}
	}
	*sent = nil
	for _, c := range []struct {
		name    string
		answers []string
		args    []string
		want    string
	}{
		{"no terminal", nil, nil, "abox: The box was on standby for 5 h, and there is no terminal to ask whether to read the comments " +
			"made meanwhile or skip them, so nothing changed. Run sudo abox standby off --read or --skip.\n"},
		{"--json", []string{"read"}, []string{"--json"}, "standby for 5 h, and there is no terminal"},
		{"another answer", []string{"maybe"}, nil, "abox: the answer is read or skip, so nothing changed\n"},
	} {
		root := onStandbyFor(t, 5*time.Hour)
		code, out, errOut, _ := asked(t, root, c.answers, append([]string{"standby", "off"}, c.args...)...)
		if code != 1 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: %d %q %q", c.name, code, out, errOut)
		}
		if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); err != nil {
			t.Errorf("%s: standby ended", c.name)
		}
	}
	if len(*sent) != 0 {
		t.Errorf("a refusal reached agentd: %q", *sent)
	}
}

// standby skip asks agentd, on standby or not, and says each source's last read; --read and --skip go with off only.
func TestStandbySkipSaysEachSource(t *testing.T) {
	root := box(t, "")
	for _, c := range []struct{ answer, want string }{
		{skipAnswer, skipSays},
		{`{"answer":"done","skipped":[]}`, "No source has read anything yet: there is no backlog to skip.\n"},
		// A source its floor or a back-off holds is asked later; it may read from the skip or from that ask
		{`{"answer":"done","skipped":[{"source":"github","at":"2026-11-10T07:00:00.000Z","from":"2026-11-10T12:02:00.000Z"},{"source":"mail"}]}`,
			"Skipped the backlog: every source reads from now; one held back is asked later and may read from then.\n" +
				"  github: its last read was 5 h ago; held back, it is asked in 2m and may read from then\n" +
				"  mail: its last read's time is not known\n"},
		{`{"answer":"queued","why":"agentd is busy. It acts on this at its next tick, unless it restarts first."}`, "agentd is busy: it skips the backlog at its next tick.\n"},
	} {
		sent := agentd(t, c.answer)
		if code, out, errOut := run(t, root, nil, "standby", "skip"); code != 0 || out != c.want || len(*sent) != 1 {
			t.Errorf("%s: %d %q %q %q", c.answer, code, out, errOut, *sent)
		}
	}
	agentd(t, skipAnswer)
	code, out, _ := run(t, root, nil, "standby", "skip", "--json")
	var got ops.SourcesSkipped
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || len(got.Skipped) != 2 || got.Skipped[0].At == "" {
		t.Errorf("--json: %d %q", code, out)
	}
	for _, args := range [][]string{{"standby", "on", "--skip"}, {"standby", "skip", "--read"}, {"standby", "off", "--read", "--skip"}} {
		if code, _, errOut := run(t, root, nil, args...); code != 2 || !strings.Contains(errOut, "--skip") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
}

// A skip agentd queues (busy beside a run's step) leaves standby on, whether --skip or the question chose it: off then
// would let the loop read the backlog the admin chose to skip. Run again, a skip done turns it off.
func TestStandbyOffStaysOnWhenTheSkipIsQueued(t *testing.T) {
	queued := `{"answer":"queued","why":"agentd is busy. It acts on this at its next tick, unless it restarts first."}`
	const says = "abox: agentd is busy and skips the backlog at its next tick, so standby stays on. " +
		"Run sudo abox standby off --skip again in a moment.\n"
	for _, c := range []struct {
		name    string
		answers []string
		args    []string
	}{{"--skip", nil, []string{"--skip"}}, {"skip typed", []string{"skip"}, nil}} {
		sent := agentd(t, queued)
		root := onStandbyFor(t, 5*time.Hour)
		code, out, errOut, _ := asked(t, root, c.answers, append([]string{"standby", "off"}, c.args...)...)
		if code != 1 || out != "" || errOut != says || len(*sent) != 1 {
			t.Errorf("%s: %d %q %q %q", c.name, code, out, errOut, *sent)
		}
		if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); err != nil {
			t.Errorf("%s: standby ended on a queued skip", c.name)
		}
		agentd(t, skipAnswer)
		if code, out, errOut, _ := asked(t, root, nil, "standby", "off", "--skip"); code != 0 || out != skipSays+offSays {
			t.Errorf("%s, again: %d %q %q", c.name, code, out, errOut)
		}
		if _, err := os.Stat(filepath.Join(root, "etc", "abox", "STANDBY")); err == nil {
			t.Errorf("%s, again: still on standby", c.name)
		}
	}
}
