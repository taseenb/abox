package history_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	aboxbox "github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/history"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	history.Register(reg)
	return reg
}

// The service account has no passwd entry here: its home is <ROOT>/home/abox.
func box(t *testing.T, fixture string) string {
	t.Helper()
	root := t.TempDir()
	state := filepath.Join(root, "home", "abox", ".local", "state", "abox")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if fixture != "" {
		data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "history", fixture+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, "runs.jsonl"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return clitest.MakeBox(t, root)
}

func run(t *testing.T, root string, args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": root})
	h.Env.Now = func() time.Time { return time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC) }
	code := h.Run(registry(), args...)
	return code, strings.ReplaceAll(h.Out.String(), root, "<ROOT>"), strings.ReplaceAll(h.Err.String(), root, "<ROOT>")
}

func sameJSON(t *testing.T, got, want string) bool {
	t.Helper()
	decode := func(s string) any {
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("not JSON: %v: %q", err, s)
		}
		return v
	}
	return reflect.DeepEqual(decode(got), decode(want))
}

var runsIDs = []string{"r1", "r2", "r3", "r4", "r0", "r5"}

// withRunColumn adds the RUN column (26 wide) to a recorded table that predates it; ids from the recorded JSON.
func withRunColumn(t *testing.T, recorded string, ids []string) string {
	t.Helper()
	lines := strings.SplitAfter(recorded, "\n")
	if last := lines[len(lines)-1]; last == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) != len(ids)+1 || !strings.HasPrefix(lines[0], "TIME (UTC)        REPO#ISSUE") {
		t.Fatalf("not a table of %d runs:\n%s", len(ids), recorded)
	}
	cell := func(s string) string { return s + strings.Repeat(" ", max(26-len(s), 0)) + "  " }
	var b strings.Builder
	for i, line := range lines {
		id := "RUN"
		if i > 0 {
			id = ids[i-1]
		}
		b.WriteString(line[:18] + cell(id) + line[18:])
	}
	return b.String()
}

func withoutRunColumn(t *testing.T, table string, ids []string) string {
	t.Helper()
	lines := strings.SplitAfter(table, "\n")
	if last := lines[len(lines)-1]; last == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) != len(ids)+1 {
		t.Fatalf("not a table of %d runs:\n%s", len(ids), table)
	}
	var b strings.Builder
	for i, line := range lines {
		id := "RUN"
		if i > 0 {
			id = ids[i-1]
		}
		if len(line) < 46 || strings.TrimRight(line[18:46], " ") != id {
			t.Fatalf("line %d has no RUN cell %q:\n%s", i, id, table)
		}
		b.WriteString(line[:18] + line[46:])
	}
	return b.String()
}

// record rewrites a case's recording: its head as it was, the table without RUN, the JSON indented as jq did.
func record(t *testing.T, golden, out, errOut string, ids []string) {
	t.Helper()
	path := filepath.Join(clitest.BoxGoldenDir(t), "history", golden+".txt")
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	head, _, ok := strings.Cut(string(old), "--- stdout\n")
	if !ok {
		t.Fatalf("%s: no stdout section", path)
	}
	switch {
	case strings.HasSuffix(golden, "json"):
		var buf bytes.Buffer
		if err := json.Indent(&buf, []byte(strings.TrimSuffix(out, "\n")), "", "  "); err != nil {
			t.Fatalf("%s: %v", golden, err)
		}
		out = buf.String() + "\n"
	case ids != nil:
		out = withoutRunColumn(t, out, ids)
	}
	if err := os.WriteFile(path, []byte(head+"--- stdout\n"+out+"--- stderr\n"+errOut), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The table byte for byte (plus RUN), the JSON as the same values; ABOX_GOLDEN_UPDATE=1 re-records.
func TestHistoryIsItsRecording(t *testing.T) {
	updating := os.Getenv("ABOX_GOLDEN_UPDATE") == "1" || clitest.Updating()
	for _, c := range []struct {
		golden, fixture string
		args            []string
		ids             []string // a table's run ids, row by row (withRunColumn)
	}{
		{"missing", "", []string{"history"}, nil},
		{"missing-json", "", []string{"history", "--json"}, nil},
		{"runs", "runs", []string{"history"}, runsIDs},
		{"runs-json", "runs", []string{"history", "--json"}, nil},
		{"hostile", "hostile", []string{"history"}, []string{"h1", "h3"}},
		{"hostile-json", "hostile", []string{"history", "--json"}, nil},
		{"sessions", "sessions", []string{"history"}, []string{"s1", "s2", "s3"}},
		{"sessions-json", "sessions", []string{"history", "--json"}, nil},
		{"empty", "empty", []string{"history"}, nil},
		{"empty-json", "empty", []string{"history", "--json"}, nil},
		{"runs-n2", "runs", []string{"history", "-n", "2"}, []string{"r0", "r5"}},
		{"runs-n0", "runs", []string{"history", "-n", "0"}, runsIDs},
		{"runs-repo", "runs", []string{"history", "--repo", "o/a"}, []string{"r1", "r3", "r5"}},
		{"runs-repo-n1-json", "runs", []string{"history", "--repo", "o/a", "-n", "1", "--json"}, nil},
		{"runs-repo-none", "runs", []string{"history", "--repo", "o/none"}, nil},
		// a project run: its project after the thread, every member's repository, found by any of them
		{"projects", "projects", []string{"history"}, nil},
		{"projects-json", "projects", []string{"history", "--json"}, nil},
		{"projects-repo-site", "projects", []string{"history", "--repo", "o/site"}, nil},
		{"projects-repo-site-json", "projects", []string{"history", "--repo", "o/site", "--json"}, nil},
		{"projects-detail", "projects", []string{"history", "p1"}, nil},
		// A project's runs, a slug in any case, the empty answer of a filter
		{"projects-project-shop", "projects", []string{"history", "--project", "shop"}, nil},
		{"projects-repo-site-case", "projects", []string{"history", "--repo", "O/Site"}, nil},
		{"projects-project-none", "projects", []string{"history", "--project", "tools"}, nil},
	} {
		if updating {
			code, out, errOut := run(t, box(t, c.fixture), c.args...)
			if want := clitest.LoadBoxCase(t, "history/"+c.golden); code != want.Exit {
				t.Fatalf("%s: exit %d, recorded %d", c.golden, code, want.Exit)
			}
			record(t, c.golden, out, errOut, c.ids)
		}
		want := clitest.LoadBoxCase(t, "history/"+c.golden)
		if c.ids != nil {
			want.Stdout = withRunColumn(t, want.Stdout, c.ids)
		}
		if want.Args != strings.Join(c.args, " ") {
			t.Fatalf("%s: the recording ran %q", c.golden, want.Args)
		}
		code, out, errOut := run(t, box(t, c.fixture), c.args...)
		if code != want.Exit || errOut != want.Stderr {
			t.Errorf("%s: exit %d stderr %q, want %d %q", c.golden, code, errOut, want.Exit, want.Stderr)
		}
		if strings.HasSuffix(c.golden, "json") {
			if strings.Count(out, "\n") != 1 || !sameJSON(t, out, want.Stdout) {
				t.Errorf("%s: %s\nwant the values of %s", c.golden, out, want.Stdout)
			}
			continue
		}
		if out != want.Stdout {
			t.Errorf("%s:\n%s\nwant:\n%s", c.golden, out, want.Stdout)
		}
	}
}

func TestWrongOptionsAreUsageErrors(t *testing.T) {
	root := box(t, "runs")
	for _, args := range [][]string{{"history", "-n", "many"}, {"history", "-n"}, {"history", "--bogus"}, {"history", "--repo"}, {"history", "--repo", ""}, {"history", "-n", "-1"}, {"history", "r1", "r2"}, {"history", "--project", ""}, {"history", "--repo", "o/a", "--project", "shop"}} {
		if code, out, errOut := run(t, root, args...); code != 2 || out != "" || errOut == "" {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
}

func TestAnUnreadableLedgerNeedsRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	root := box(t, "runs")
	home := filepath.Join(root, "home", "abox")
	if err := os.Chmod(home, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(home, 0o755)
	code, _, errOut := run(t, root, "history")
	if code != 1 || errOut != "abox: run history needs root. Run sudo abox history\n" {
		t.Fatalf("exit %d %q", code, errOut)
	}
}

func TestARunningRunLastsUntilNow(t *testing.T) {
	root := box(t, "")
	ledger := `{"ts":"2026-11-11T11:00:00Z","run_id":"x","source":"github","thread":"o/a#1","repo":"o/a","stage":"run_started"}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "home", "abox", ".local", "state", "abox", "runs.jsonl"), []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := run(t, root, "history", "--json")
	if !strings.Contains(out, `"outcome":"running"`) || !strings.Contains(out, `"duration_s":3600`) {
		t.Fatalf("%s", out)
	}
	_, out, _ = run(t, root, "history")
	if !strings.Contains(out, "running") || !strings.Contains(out, "1h00m") {
		t.Fatalf("%s", out)
	}
}

// Repo host words are shown in the provider's words from agentd's status; --json keeps the ledger's.
func TestTheLedgersWordsAreShownInTheHostsWords(t *testing.T) {
	root := box(t, "")
	state := filepath.Join(root, "home", "abox", ".local", "state", "abox")
	line := func(stage, extra string) string {
		return `{"ts":"2026-11-11T11:00:00Z","run_id":"x","source":"github","thread":"o/a#1","repo":"o/a","stage":"` + stage + `"` + extra + "}\n"
	}
	ledger := line("run_started", "") + line("step", `,"step":"change","phase":"end","outcome":"ok"`) +
		line("thread_closed", "") + line("run_finished", `,"verdict":"change-merged"`)
	if err := os.WriteFile(filepath.Join(state, "runs.jsonl"), []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	status := func(doc string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(state, "status.json"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	status(`{"sources":{"github":{"state":"ok","words":{"thread":"issue","threads":"issues"}}},` +
		`"repo_host":{"name":"github","auth":"app","state":"ok","words":{"change":"pull request","changes":"pull requests","short":"PR"}}}`)
	_, out, _ := run(t, root, "history", "--json")
	if !strings.Contains(out, `"outcome":"change-merged"`) {
		t.Fatalf("--json: %s", out)
	}
	_, out, _ = run(t, root, "history")
	if !strings.Contains(out, "pull request merged") || strings.Contains(out, "change-merged") {
		t.Fatalf("human: %s", out)
	}
	_, out, _ = run(t, root, "history", "x")
	for _, want := range []string{"run x  o/a#1  run  pull request merged\n", "issue closed", "\npull request "} {
		if !strings.Contains(out, want) {
			t.Errorf("detail lacks %q:\n%s", want, out)
		}
	}
	status(`{"sources":{"github":{"words":{"thread":"ticket","threads":"tickets"}}},"repo_host":{"words":{"change":"merge request","changes":"merge requests"}}}`)
	if _, out, _ = run(t, root, "history", "x"); !strings.Contains(out, "merge request merged") || !strings.Contains(out, "ticket closed") {
		t.Errorf("another provider's words:\n%s", out)
	}
	status(`{"repo_host":{"words":{"change":"[x](y)","changes":"x"}}}`)
	if _, out, _ = run(t, root, "history", "x"); !strings.Contains(out, "change merged") || !strings.Contains(out, "thread closed") {
		t.Errorf("no words (or a bad one): the neutral ones:\n%s", out)
	}
	if old := aboxbox.Shown(aboxbox.NeutralWords, "pull-merged"); old != "pull-merged" {
		t.Errorf("an older ledger's word: %q", old)
	}
}

func TestTheClientReadsEitherReleasesAnswer(t *testing.T) {
	want := withRunColumn(t, clitest.LoadBoxCase(t, "history/runs").Stdout, runsIDs)
	for _, golden := range []string{"history/runs-json"} {
		raw := clitest.LoadBoxCase(t, golden).Stdout
		_, compact, _ := run(t, box(t, "runs"), "history", "--json")
		for _, answer := range []string{raw, compact} {
			res, err := cli.DecodeAs[history.History]([]byte(answer))
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			res.Human(&buf, nil)
			if buf.String() != want {
				t.Errorf("decoded %q:\n%s\nwant:\n%s", answer[:20], buf.String(), want)
			}
		}
	}
	res, err := cli.DecodeAs[history.History]([]byte("[]\n"))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	res.Human(&buf, nil)
	if buf.String() != "no runs recorded\n" {
		t.Fatalf("%q", buf.String())
	}
}

// A project run's answer reads back to the same table on the client: the project after the thread.
func TestTheClientReadsAProjectRun(t *testing.T) {
	res, err := cli.DecodeAs[history.History]([]byte(clitest.LoadBoxCase(t, "history/projects-json").Stdout))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	res.Human(&buf, nil)
	if want := clitest.LoadBoxCase(t, "history/projects").Stdout; buf.String() != want {
		t.Errorf("decoded:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestDuration(t *testing.T) {
	for s, want := range map[int64]string{0: "0s", 35: "35s", 60: "1m00s", 252: "4m12s", 3599: "59m59s", 3600: "1h00m", 3727: "1h02m", 90000: "25h00m", -1: "?"} {
		if got := history.Duration(s); got != want {
			t.Errorf("%d: %q, want %q", s, got, want)
		}
	}
}

func TestOneRunsDetail(t *testing.T) {
	root := box(t, "runs")
	code, out, errOut := run(t, root, "history", "r1")
	if code != 0 || !strings.HasPrefix(out, "run r1  o/a#3  run  delivered\n") || !strings.Contains(out, "\nSTAGES\n") ||
		!strings.Contains(out, "build_started") || !strings.Contains(out, "PR #34") {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	code, out, _ = run(t, root, "history", "r1", "--json")
	var d history.Detail
	if err := json.Unmarshal([]byte(out), &d); err != nil || code != 0 || d.Run.RunID != "r1" || len(d.Stages) < 3 {
		t.Fatalf("--json: exit %d %v %s", code, err, out)
	}
	// the client tells the detail from the history by its first byte
	for _, answer := range []string{out, "[]"} {
		var want any = history.Detail{}
		if answer == "[]" {
			want = history.History{}
		}
		res, err := registry().All()[0].Decode([]byte(answer))
		if err != nil || reflect.TypeOf(res) != reflect.TypeOf(want) {
			t.Errorf("decode %.10q: %T %v", answer, res, err)
		}
	}
	if code, _, errOut := run(t, root, "history", "nope"); code != 1 || !strings.Contains(errOut, "no run nope in <ROOT>/home/abox/.local/state/abox/runs.jsonl") {
		t.Errorf("an unknown run: exit %d %q", code, errOut)
	}
}

// Past the limit the command says older runs are not shown; with -n met by the recent runs it says nothing.
func TestHistoryPastTheLimitSaysSo(t *testing.T) {
	b, l := aboxbox.LedgerBlock, aboxbox.LedgerLimit
	aboxbox.LedgerBlock, aboxbox.LedgerLimit = 512, 4096
	t.Cleanup(func() { aboxbox.LedgerBlock, aboxbox.LedgerLimit = b, l })
	root := box(t, "")
	var ledger strings.Builder
	for i := 0; i < 40; i++ {
		for _, stage := range []string{"run_started", "run_finished"} {
			fmt.Fprintf(&ledger, `{"ts":"2026-11-11T10:%02d:00Z","run_id":"r%02d","source":"github","thread":"o/a#%d","repo":"o/a","stage":%q,"pad":"%s"}`+"\n", i, i, i, stage, strings.Repeat("x", 60))
		}
	}
	if err := os.WriteFile(filepath.Join(root, "home", "abox", ".local", "state", "abox", "runs.jsonl"), []byte(ledger.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, root, "history", "-n", "0"); code != 0 || !strings.Contains(out, "r39") || strings.Contains(out, "r00") ||
		errOut != "abox: warning: the ledger is larger than 0 MiB, so older runs are not shown\n" {
		t.Errorf("-n 0: exit %d\n%s%s", code, out, errOut)
	}
	if code, out, errOut := run(t, root, "history", "-n", "3"); code != 0 || strings.Count(out, "\n") != 4 || errOut != "" {
		t.Errorf("-n 3: exit %d\n%s%s", code, out, errOut)
	}
	if code, _, errOut := run(t, root, "history", "r00"); code != 1 || !strings.Contains(errOut, "Older runs are not shown") {
		t.Errorf("an old run: exit %d %q", code, errOut)
	}
}

// The REPO#ISSUE column's width counts a project run's ` (NAME)` suffix: with plain and project rows mixed, every row's
// TRIGGER starts at the header's.
func TestTheThreadColumnCountsTheProjectsSuffix(t *testing.T) {
	answer := `[{"run_id":"a","started":"2020-11-02T10:00:00Z","thread":"octo/website-frontend#123","trigger":"alice","outcome":"delivered"},
{"run_id":"b","started":"2020-11-02T11:00:00Z","thread":"octo/website-frontend#124","project":"storefront-demo","trigger":"bob","outcome":"delivered"},
{"run_id":"c","started":"2020-11-02T12:00:00Z","thread":"o/r#1","project":"shop","trigger":"carol","outcome":"delivered"}]`
	res, err := cli.DecodeAs[history.History]([]byte(answer))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	res.Human(&buf, nil)
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	at := strings.Index(lines[0], "TRIGGER")
	for i, who := range []string{"alice", "bob", "carol"} {
		if got := strings.Index(lines[i+1], who); got != at {
			t.Errorf("row %d: TRIGGER at %d, the header's at %d:\n%s", i+1, got, at, buf.String())
		}
	}
	if !strings.Contains(lines[2], "octo/website-frontend#124 (storefront-demo)  bob") {
		t.Errorf("the project's row:\n%s", buf.String())
	}
}

// A run named by its last 8 hex digits is the ledger's one run that ends with them; a blocked run's detail shows its
// class and its recovery steps.
func TestHistoryTakesAShortRunAndShowsABlocksSteps(t *testing.T) {
	root := box(t, "")
	a, b, c := "20261111100000000-0123abcd", "20261111103000000-4567ef01", "20261111110000000-4567ef01"
	line := func(id, ts, stage, extra string) string {
		return `{"run_id":"` + id + `","ts":"2026-11-11T` + ts + `Z","source":"github","thread":"o/a#5","repo":"o/a","stage":"` + stage + `"` + extra + "}\n"
	}
	ledger := line(a, "10:00:00", "run_started", "") +
		line(a, "10:05:00", "blocked", `,"reason":"push refused\nmore","class":"push","recover":"The box could not push.\nRun sudo abox doctor."`) +
		line(b, "10:30:00", "run_started", "") + line(c, "11:00:00", "run_started", "")
	if err := os.WriteFile(filepath.Join(root, "home", "abox", ".local", "state", "abox", "runs.jsonl"), []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, root, "history", "0123abcd")
	want := "run " + a + "  o/a#5  run  blocked\n  reason:   push refused\n  class:    push\n  recover:\n  - The box could not push.\n  - Run sudo abox doctor.\n"
	if code != 0 || !strings.HasPrefix(out, want) {
		t.Errorf("a short id: exit %d\n%s%s", code, out, errOut)
	}
	if code, out, _ := run(t, root, "history", a, "--json"); code != 0 || !strings.Contains(out, `"class":"push"`) ||
		!strings.Contains(out, `"recover":["The box could not push.","Run sudo abox doctor."]`) {
		t.Errorf("--json: exit %d %s", code, out)
	}
	for arg, words := range map[string]string{
		"deadbeef": "no run ends with deadbeef",
		"4567ef01": "4567ef01 matches 2 runs: " + b + ", " + c + ". Name the full id",
	} {
		if code, out, errOut := run(t, root, "history", arg); code != 1 || out != "" || !strings.Contains(errOut, words) {
			t.Errorf("%s: exit %d %q %q", arg, code, out, errOut)
		}
	}
}

// A held run's detail names the files a person approves, and its reason in words; --json keeps the ledger's.
func TestHistoryShowsAChangeThatWaitsForApproval(t *testing.T) {
	root := box(t, "")
	id := "20261227100000000-0123abcd"
	ledger := `{"run_id":"` + id + `","ts":"2026-12-27T10:00:00Z","source":"github","thread":"o/a#5","repo":"o/a","stage":"run_started"}` + "\n" +
		`{"run_id":"` + id + `","ts":"2026-12-27T10:05:00Z","source":"github","thread":"o/a#5","repo":"o/a","stage":"paused","reason":"push","guarded":["ci/a.yml"],"guarded_more":1,"high_risk":["go.mod"]}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "home", "abox", ".local", "state", "abox", "runs.jsonl"), []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, root, "history", id)
	want := "paused\n  reason:   waits for approval to push\n  security-sensitive: waiting for approval\n  - ci/a.yml\n  - and 1 more\n  high-risk:\n  - go.mod\n"
	if code != 0 || !strings.Contains(out, want) {
		t.Errorf("exit %d %s\n got %q\nwant it to hold %q", code, errOut, out, want)
	}
	if _, out, _ := run(t, root, "history", id, "--json"); !strings.Contains(out, `"reason":"push"`) || !strings.Contains(out, `"guarded":{"list":["ci/a.yml"],"more":1}`) {
		t.Errorf("--json: %s", out)
	}
}
