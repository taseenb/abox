//go:build aboxtesthooks

package task_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/task"
	"github.com/taseenb/abox/cli/internal/ops"
)

const (
	oldRun = "20261117100000000-0123abcd"
	newRun = "20261117110000000-4567ef01"
)

// box: an installed box whose ledger holds the task's two runs (the first blocked, the second in flight).
func box(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	etc := filepath.Join(root, "etc", "abox")
	state := filepath.Join(root, "home", "abox", ".local", "state", "abox")
	for _, dir := range []string{etc, state} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ledger := `{"run_id":"` + oldRun + `","ts":"2026-11-17T10:00:00.000Z","stage":"run_started","source":"github","thread":"o/r#5","repo":"o/r"}` + "\n" +
		`{"run_id":"` + oldRun + `","ts":"2026-11-17T10:05:00.000Z","stage":"blocked","source":"github","thread":"o/r#5","repo":"o/r","reason":"x","cost_total_usd":0.25}` + "\n" +
		`{"run_id":"` + newRun + `","ts":"2026-11-17T11:00:00.000Z","stage":"run_started","source":"github","thread":"o/r#5","repo":"o/r"}` + "\n"
	for path, text := range map[string]string{
		filepath.Join(etc, "instance.json"): `{"schema":"abox/instance@1","schema_version":1}`,
		filepath.Join(etc, "config.json"):   `{"schema_version":4}`,
		filepath.Join(state, "runs.jsonl"):  ledger,
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func run(t *testing.T, root string, args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	reg := cli.NewRegistry()
	task.Register(reg)
	code := h.Run(reg, args...)
	return code, h.Out.String(), h.Err.String()
}

var (
	view5  = map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "state": "working", "phase": "building", "run_id": newRun}
	detail = map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "state": "working", "phase": "building",
		"run_id": newRun, "since": "2026-11-10T11:30:00.000Z", "cost_usd": 0.25, "runs": []string{oldRun, newRun}, "steers": 1,
		"kept": []map[string]string{{"repo": "o/r", "branch": "agent/issue-5", "base": "main"}}}
	other = map[string]any{"key": "slack:o/r#5", "source": "slack", "thread": "o/r#5", "repo": "o/r", "state": "blocked", "cost_usd": 0, "runs": []string{}, "steers": 0}
)

// agentd: the control socket's fake, the list of tasks and the answer to a write; the writes' bodies are kept.
func agentd(t *testing.T, tasks []map[string]any, answer map[string]any) *[]string {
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
		var body any = answer
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/tasks":
			body = map[string]any{"tasks": tasks}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/handoffs"):
			body = map[string]any{"handoffs": handoffs}
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/handoffs/"):
			body = map[string]any{"handoff": handoff}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/decisions"):
			body = decisionLog
		case r.Method == http.MethodGet && (tasks[0]["handoffs"] != nil || tasks[0]["decisions"] != nil || tasks[0]["state"] == "done" || tasks[0]["plan"] != nil || tasks[0]["push"] != nil):
			body = tasks[0]
		case r.Method == http.MethodGet:
			body = detail
		default:
			data, _ := io.ReadAll(r.Body)
			sent = append(sent, string(data))
		}
		_ = json.NewEncoder(w).Encode(body)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	t.Cleanup(ops.SetControlSocket(socket))
	return &sent
}

func TestTasksListsAndShowsOne(t *testing.T) {
	root := box(t)
	agentd(t, []map[string]any{detail}, nil)
	code, out, errOut := run(t, root, "tasks")
	want := "TASK          STATE               COST   FOR\ngithub:o/r#5  working (building)  $0.25  30m\n"
	if code != 0 || out != want {
		t.Errorf("tasks: exit %d stdout %q stderr %q", code, out, errOut)
	}
	for _, arg := range []string{"github:o/r#5", "o/r#5", oldRun} {
		code, out, errOut = run(t, root, "tasks", arg)
		want = "github:o/r#5\n  state   working (building)\n  for     30m\n  cost    $0.25\n  steers  1 queued\n" +
			"  kept    o/r on agent/issue-5 (from main)\n\n  RUN                         PHASE     OUTCOME  COST\n" +
			"  " + newRun + "  building  running  -\n  " + oldRun + "  run       blocked  $0.25\n"
		if code != 0 || out != want {
			t.Errorf("tasks %s: exit %d stdout %q stderr %q", arg, code, out, errOut)
		}
	}
}

// On a terminal of 80 columns or more a task with a run in flight shows its lane, by status.json, and a question the
// explorer answers its one station; a pipe, a narrower terminal and --json read as they did.
func TestTasksShowsTheLanesOnAWideTerminal(t *testing.T) {
	root := box(t)
	status := filepath.Join(root, "home", "abox", ".local", "state", "abox", "status.json")
	asked := map[string]any{"key": "github:o/r#7", "source": "github", "thread": "o/r#7", "repo": "o/r", "state": "done", "cost_usd": 0, "runs": []string{}, "steers": 0,
		"since": "2026-11-10T11:30:00.000Z", "explore": map[string]any{"state": "running", "at": "2026-11-10T11:30:00.000Z"}}
	agentd(t, []map[string]any{detail, asked, other}, nil)
	list := func(width int, args ...string) string {
		h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "NO_COLOR": "1"})
		h.Env.OutTTY, h.Env.Width = width > 0, func() int { return width }
		reg := cli.NewRegistry()
		task.Register(reg)
		if code := h.Run(reg, append([]string{"tasks"}, args...)...); code != 0 {
			t.Fatalf("exit %d: %s", code, h.Err.String())
		}
		return h.Out.String()
	}
	piped, asJSON := list(0), list(0, "--json")
	if strings.Contains(piped, "LANE") || !strings.HasPrefix(piped, "TASK          STATE               COST   FOR\n") {
		t.Errorf("a pipe:\n%s", piped)
	}
	if err := os.WriteFile(status, []byte(`{"state":"running","runs":[{"run_id":"`+newRun+`","phase":"building","agents":[{"agent":"lead","state":"active"},{"agent":"builder","state":"active"}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "TASK          STATE               LANE                  COST   FOR\n" +
		"github:o/r#5  working (building)  t ── l ── B ── r ┃ ○  $0.25  30m\n" +
		"github:o/r#7  done · answering    E                     $0.00  30m\n" +
		"slack:o/r#5   blocked                                   $0.00\n"
	if got := list(80); got != want {
		t.Errorf("80 columns:\n%s\nwant\n%s", got, want)
	}
	if got := list(79); got != piped || list(0) != piped || list(80, "--json") != asJSON {
		t.Errorf("a pipe, 79 columns and --json change nothing:\n%s", got)
	}
}

func TestStopRetrySteerPrintTheAnswer(t *testing.T) {
	answer := func(kind, why, applied string) map[string]any {
		a := map[string]any{"answer": kind, "why": why, "task": view5}
		if applied != "" {
			a["applied"] = applied
		}
		return a
	}
	for _, c := range []struct {
		args   []string
		answer map[string]any
		code   int
		out    string
		sent   string
	}{
		{[]string{"stop", "o/r#5"}, answer("accepted", "The run was stopped.", ""), 0, "Accepted: The run was stopped.\n",
			`{"task":{"source":"github","thread":"o/r#5"},"verb":"stop","via":"cli"}`},
		{[]string{"retry", newRun, "--message", "use v2"}, answer("queued", "agentd is busy. It acts on this at its next tick, unless it restarts first.", ""), 0,
			"Queued: agentd is busy. It acts on this at its next tick, unless it restarts first.\n", `{"task":{"run":"` + newRun + `"},"text":"use v2","verb":"retry","via":"cli"}`},
		{[]string{"retry", "github:o/r#5"}, answer("refused", "The box is on standby. Run `sudo abox standby off` first.", ""), 1,
			"Refused: The box is on standby. Run `sudo abox standby off` first.\n", `{"task":{"source":"github","thread":"o/r#5"},"verb":"retry","via":"cli"}`},
		{[]string{"steer", "o/r#5", "add", "a", "test"}, answer("accepted", "The message was sent to the run. The agent reads it at its next step.", "now"), 0,
			"Accepted (applied now): The message was sent to the run. The agent reads it at its next step.\n",
			`{"task":{"source":"github","thread":"o/r#5"},"text":"add a test","verb":"steer","via":"cli"}`},
		{[]string{"steer", "github:o/r#5", "later"}, answer("queued", "The message is queued. The agent reads it after this step.", "after-step"), 0,
			"Queued (for after this step): The message is queued. The agent reads it after this step.\n",
			`{"task":{"source":"github","thread":"o/r#5"},"text":"later","verb":"steer","via":"cli"}`},
	} {
		sent := agentd(t, []map[string]any{detail}, c.answer)
		code, out, errOut := run(t, box(t), c.args...)
		if code != c.code || out != c.out {
			t.Errorf("%v: exit %d stdout %q stderr %q", c.args, code, out, errOut)
		}
		if len(*sent) != 1 || strings.TrimSpace((*sent)[0]) != c.sent {
			t.Errorf("%v: sent %q", c.args, *sent)
		}
	}
}

func TestAThreadTwoTasksHaveIsRefusedWithTheMatches(t *testing.T) {
	sent := agentd(t, []map[string]any{detail, other}, nil)
	root := box(t)
	code, out, errOut := run(t, root, "stop", "o/r#5")
	if code != 1 || out != "Refused: 2 tasks have the thread o/r#5: github:o/r#5, slack:o/r#5. Name one as SOURCE:THREAD\n" || len(*sent) != 0 {
		t.Errorf("exit %d stdout %q stderr %q sent %q", code, out, errOut, *sent)
	}
	code, out, _ = run(t, root, "tasks", "o/r#9")
	if code != 1 || out != "" {
		t.Errorf("an unknown thread: exit %d stdout %q", code, out)
	}
}

func TestUsageAndAgentdDown(t *testing.T) {
	root := box(t)
	t.Cleanup(ops.SetControlSocket(filepath.Join(t.TempDir(), "none")))
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"stop"}, 2, "stop needs one TASK"},
		{[]string{"retry", "a", "b"}, 2, "retry needs one TASK"},
		{[]string{"steer", "o/r#5"}, 2, "steer needs a TASK and a TEXT"},
		{[]string{"stop", newRun}, 1, "agentd is not running. Run `sudo abox doctor`."},
		{[]string{"tasks"}, 1, "agentd is not running. Run `sudo abox doctor`."},
	} {
		code, out, errOut := run(t, root, c.args...)
		if code != c.code || out != "" || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d stdout %q stderr %q", c.args, code, out, errOut)
		}
	}
}

// A run's last 8 hex digits name it: the task it is of, and agentd is sent the full id; none or several are refused
// with the words.
func TestARunsLastEightHexDigitsNameIt(t *testing.T) {
	root := box(t)
	agentd(t, []map[string]any{detail}, nil)
	if code, out, errOut := run(t, root, "tasks", "0123abcd"); code != 0 || !strings.HasPrefix(out, "github:o/r#5\n") {
		t.Errorf("tasks SHORT: exit %d stdout %q stderr %q", code, out, errOut)
	}
	sent := agentd(t, []map[string]any{detail}, map[string]any{"answer": "accepted", "why": "The run was stopped.", "task": view5})
	if code, out, _ := run(t, root, "stop", "4567ef01"); code != 0 || out != "Accepted: The run was stopped.\n" || len(*sent) != 1 ||
		strings.TrimSpace((*sent)[0]) != `{"task":{"run":"`+newRun+`"},"verb":"stop","via":"cli"}` {
		t.Errorf("stop SHORT: exit %d stdout %q sent %q", code, out, *sent)
	}
	twin := map[string]any{"key": "github:o/r#6", "source": "github", "thread": "o/r#6", "repo": "o/r", "state": "blocked",
		"cost_usd": 0, "runs": []string{"20261117120000000-4567ef01"}, "steers": 0}
	sent = agentd(t, []map[string]any{detail, twin}, nil)
	for arg, words := range map[string]string{
		"deadbeef": "Refused: no run ends with deadbeef\n",
		"4567ef01": "Refused: 4567ef01 matches 2 runs: " + newRun + ", 20261117120000000-4567ef01. Name the full id\n",
	} {
		if code, out, _ := run(t, root, "retry", arg); code != 1 || out != words || len(*sent) != 0 {
			t.Errorf("retry %s: exit %d stdout %q sent %q", arg, code, out, *sent)
		}
	}
}
