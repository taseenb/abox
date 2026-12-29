package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

var now = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

func world(t *testing.T) (Deps, string) {
	t.Helper()
	root := t.TempDir()
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"}
	getenv := func(k string) string { return env[k] }
	p, err := box.PathsFromEnv(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Etc, 0o755); err != nil {
		t.Fatal(err)
	}
	s := sys.Session{Getenv: getenv, Now: func() time.Time { return now }, FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}}
	return Deps{S: s, P: p, Actor: Actor{Via: ViaCLI, User: "tester"}}, root
}

func auditLines(t *testing.T, d Deps) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(AuditPath(d.P))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("a line that is not JSON: %q", line)
		}
		out = append(out, m)
	}
	return out
}

// Catalog is every operation, by name.
func Catalog() []*Op {
	all := make([]*Op, 0, len(catalog))
	for _, op := range catalog {
		all = append(all, op)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all
}

func TestTheCatalog(t *testing.T) {
	t.Parallel()
	var got []string
	for _, op := range released() {
		got = append(got, fmt.Sprintf("%s write=%v root=%v sensitive=%v", op.Name, op.Write, op.Root, op.Sensitive))
	}
	want := []string{
		"abox.ask_stream write=false root=true sensitive=false",
		"audit.list write=false root=true sensitive=false",
		"auth.set write=true root=true sensitive=true",
		"auth.status write=false root=true sensitive=false",
		"auth.test write=false root=true sensitive=false",
		"backup.status write=false root=true sensitive=false",
		"box.glance write=false root=true sensitive=false",
		"catalog.models write=false root=true sensitive=false",
		"config.backups write=false root=true sensitive=false",
		"config.deployed write=false root=true sensitive=false",
		"config.read write=false root=true sensitive=false",
		"config.replace write=true root=true sensitive=true",
		"config.restore write=true root=true sensitive=true",
		"config.state write=false root=true sensitive=false",
		"config.validate write=false root=true sensitive=false",
		"config.write write=true root=true sensitive=true",
		"doctor.report write=false root=true sensitive=false",
		"ext.add write=true root=true sensitive=true",
		"ext.backup write=true root=true sensitive=false",
		"ext.list write=false root=false sensitive=false",
		"ext.purge write=true root=true sensitive=true",
		"ext.remove write=true root=true sensitive=false",
		"ext.restore write=true root=true sensitive=true",
		"ext.stage write=true root=true sensitive=true",
		"ext.status write=false root=false sensitive=false",
		"ext.update write=true root=true sensitive=true",
		"harness.default write=true root=true sensitive=false",
		"harness.files_list write=false root=true sensitive=false",
		"harness.files_read write=false root=true sensitive=false",
		"harness.files_remove write=true root=true sensitive=true",
		"harness.files_write write=true root=true sensitive=true",
		"harness.show write=false root=true sensitive=false",
		"harness.signin write=false root=true sensitive=false",
		"harness.status write=false root=true sensitive=false",
		"journal.follow write=false root=true sensitive=false",
		"journal.read write=false root=true sensitive=false",
		"limits.set write=true root=true sensitive=false",
		"logs.list write=false root=true sensitive=false",
		"logs.read write=false root=true sensitive=false",
		"model.set write=true root=true sensitive=false",
		"model.show write=false root=true sensitive=false",
		"people.add write=true root=true sensitive=true",
		"people.list write=false root=true sensitive=false",
		"people.remove write=true root=true sensitive=true",
		"projects.add write=true root=true sensitive=true",
		"projects.list write=false root=true sensitive=false",
		"projects.remove write=true root=true sensitive=true",
		"projects.rename write=true root=true sensitive=true",
		"projects.set write=true root=true sensitive=true",
		"prompts.backups write=false root=true sensitive=false",
		"prompts.keep write=true root=true sensitive=true",
		"prompts.list write=false root=true sensitive=false",
		"prompts.read write=false root=true sensitive=false",
		"prompts.reset write=true root=true sensitive=true",
		"prompts.restore write=true root=true sensitive=true",
		"prompts.write write=true root=true sensitive=true",
		"provider.list write=false root=true sensitive=false",
		"provider.login write=true root=true sensitive=true",
		"provider.logout write=true root=true sensitive=true",
		"provider.test write=false root=true sensitive=false",
		"repos.add write=true root=true sensitive=true",
		"repos.candidates write=false root=true sensitive=false",
		"repos.host write=false root=true sensitive=false",
		"repos.inspect write=false root=true sensitive=false",
		"repos.list write=false root=true sensitive=false",
		"repos.remove write=true root=true sensitive=true",
		"repos.set write=true root=true sensitive=true",
		"secret.import write=true root=true sensitive=true",
		"secret.list write=false root=true sensitive=false",
		"secret.put write=true root=true sensitive=true",
		"secret.remove write=true root=true sensitive=true",
		"session.prefs write=true root=true sensitive=true",
		"session.prepare write=true root=true sensitive=false",
		"session.push write=true root=true sensitive=true",
		"skills.state write=false root=true sensitive=false",
		"skills.write write=true root=true sensitive=true",
		"sources.skip write=true root=true sensitive=false",
		"standby.off write=true root=true sensitive=false",
		"standby.on write=true root=true sensitive=false",
		"task.decisions write=false root=true sensitive=false",
		"task.go write=true root=true sensitive=false",
		"task.handoff write=false root=true sensitive=false",
		"task.list write=false root=true sensitive=false",
		"task.pause write=true root=true sensitive=false",
		"task.resume write=true root=true sensitive=false",
		"task.retry write=true root=true sensitive=false",
		"task.show write=false root=true sensitive=false",
		"task.steer write=true root=true sensitive=false",
		"task.stop write=true root=true sensitive=false",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the catalog:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, ok := Lookup("stop.all"); ok {
		t.Fatal("an unknown operation was found")
	}
}

func TestArgumentsAreDecodedStrictly(t *testing.T) {
	t.Parallel()
	list := Must("audit.list")
	for raw, want := range map[string]string{
		``:                   "",
		`null`:               "",
		`{}`:                 "",
		`{"n":5}`:            "",
		`{"n":5,"evil":"x"}`: "the arguments do not fit: an unknown field",
		`{"n":"secret"}`:     "the arguments do not fit: n is not a int",
		`{"n":5} {"n":6}`:    "the arguments are more than one value",
		`{"n":5,"n":6}`:      "the arguments do not fit: a field is given twice",
		`{"N":5}`:            "the arguments do not fit: n is written in another case",
		`[1]`:                "the arguments do not fit: not the operation's JSON object",
		`"secret"`:           "the arguments do not fit: not the operation's JSON object",
	} {
		args, err := list.Decode(json.RawMessage(raw))
		got := ""
		if err != nil {
			got = err.Error()
			if KindOf(err) != KindBadRequest {
				t.Errorf("%s: kind %s", raw, KindOf(err))
			}
		} else if _, ok := args.(AuditListArgs); !ok {
			t.Errorf("%s: decoded as %T", raw, args)
		}
		if got != want {
			t.Errorf("%s: %q, want %q", raw, got, want)
		}
		if strings.Contains(got, "evil") || strings.Contains(got, "secret") {
			t.Errorf("%s: the refusal repeats the request: %q", raw, got)
		}
	}
	if _, err := Must("standby.on").Decode(json.RawMessage(`{"force":true}`)); KindOf(err) != KindBadRequest {
		t.Fatalf("standby.on takes no arguments: %v", err)
	}
}

func TestDoRunsAWriteAndAuditsIt(t *testing.T) {
	t.Parallel()
	d, root := world(t)
	res, err := Do(context.Background(), d, Must("standby.on"), NoArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if sw := res.(Switched); !sw.Standby || sw.File != d.P.Paused {
		t.Fatalf("%+v", sw)
	}
	if _, err := os.Stat(d.P.Paused); err != nil {
		t.Fatal("STANDBY was not made")
	}
	d.Request = "0123456789abcdef"
	d.Actor = Actor{Via: ViaWeb, Session: "deadbeef", LoginAt: now}
	if _, err := Do(context.Background(), d, Must("standby.off"), NoArgs{}); err != nil {
		t.Fatal(err)
	}
	lines := auditLines(t, d)
	if len(lines) != 2 {
		t.Fatalf("%d lines", len(lines))
	}
	first, _ := json.Marshal(lines[0])
	if !regexp.MustCompile(`^\{"actor":\{"user":"tester"\},"args":\{\},"id":"[0-9a-f]{16}","ms":0,"op":"standby.on","outcome":"ok","ts":"2026-11-10T12:00:00.000Z","via":"cli"\}$`).Match(first) {
		t.Fatalf("the CLI's line: %s", first)
	}
	second, _ := json.Marshal(lines[1])
	if string(second) != `{"actor":{"session":"deadbeef"},"args":{},"id":"0123456789abcdef","ms":0,"op":"standby.off","outcome":"ok","ts":"2026-11-10T12:00:00.000Z","via":"web"}` {
		t.Fatalf("the web's line: %s", second)
	}
	info, err := os.Stat(AuditPath(d.P))
	if err != nil || info.Mode().Perm() != AuditMode {
		t.Fatalf("the trail: %v %v", info, err)
	}
	if dir, _ := os.Stat(filepath.Join(root, "var", "log", "abox")); dir.Mode().Perm() != 0o750 {
		t.Fatalf("the logs directory made: %v", dir.Mode())
	}
}

func TestAReadIsNotAudited(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	if _, err := Do(context.Background(), d, Must("audit.list"), AuditListArgs{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(AuditPath(d.P)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a read wrote the trail: %v", err)
	}
}

func TestTheAuditLineNamesOnlyWhatItsOperationPicks(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	type args struct {
		Run   string
		Token string
	}
	refuse := &Op{Name: "test.refuse", Write: true, Timeout: time.Second, Decode: strict[args],
		Run:       typed(func(context.Context, Deps, args) (NoArgs, error) { return NoArgs{}, Refused("RUN is not in flight") }),
		AuditArgs: func(a any) map[string]any { return map[string]any{"run": a.(args).Run} }}
	fail := &Op{Name: "test.fail", Write: true, Timeout: time.Second, Decode: strict[args],
		Run: typed(func(context.Context, Deps, args) (NoArgs, error) { return NoArgs{}, errors.New("the disk is full") })}
	a := args{Run: "20261110120000000-deadbeef", Token: "ghp_SECRETVALUE"}
	if _, err := Do(context.Background(), d, refuse, a); err == nil {
		t.Fatal("the refusal was lost")
	}
	if _, err := Do(context.Background(), d, fail, a); err == nil {
		t.Fatal("the failure was lost")
	}
	lines := auditLines(t, d)
	if lines[0]["outcome"] != "refused" || lines[0]["detail"] != "RUN is not in flight" || fmt.Sprint(lines[0]["args"]) != "map[run:20261110120000000-deadbeef]" {
		t.Fatalf("the refusal's line: %v", lines[0])
	}
	if lines[1]["outcome"] != "failed" || lines[1]["detail"] != "the disk is full" || fmt.Sprint(lines[1]["args"]) != "map[]" {
		t.Fatalf("the failure's line: %v", lines[1])
	}
	data, _ := os.ReadFile(AuditPath(d.P))
	if bytes.Contains(data, []byte("SECRETVALUE")) {
		t.Fatal("the trail holds a value")
	}
}

func TestAnAuditThatCannotBeWrittenIsAWarning(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	if err := os.MkdirAll(AuditPath(d.P), 0o755); err != nil { // a directory where the file goes
		t.Fatal(err)
	}
	var warned []string
	d.Warn = func(format string, args ...any) { warned = append(warned, fmt.Sprintf(format, args...)) }
	if _, err := Do(context.Background(), d, Must("standby.on"), NoArgs{}); err != nil {
		t.Fatalf("the operation failed with its audit: %v", err)
	}
	if len(warned) != 1 || !strings.HasPrefix(warned[0], "the audit trail "+AuditPath(d.P)+" was not written: ") {
		t.Fatalf("%q", warned)
	}
}

func TestTheTrailIsPrunedPastItsSize(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	if err := os.MkdirAll(d.P.LogDir, 0o750); err != nil {
		t.Fatal(err)
	}
	old := fmt.Sprintf(`{"ts":"%s","op":"standby.on","pad":"%s"}`+"\n", now.Add(-33*24*time.Hour).Format(auditTime), strings.Repeat("x", 1000))
	recent := fmt.Sprintf(`{"ts":"%s","op":"standby.off"}`+"\n", now.Add(-30*24*time.Hour).Format(auditTime))
	undated := "not a line abox wrote\n"
	content := strings.Repeat(old, 1100) + recent + undated
	if err := os.WriteFile(AuditPath(d.P), []byte(content), AuditMode); err != nil {
		t.Fatal(err)
	}
	if _, err := Do(context.Background(), d, Must("standby.on"), NoArgs{}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(AuditPath(d.P))
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 3 || lines[0]+"\n" != recent || lines[1]+"\n" != undated || !strings.Contains(lines[2], `"op":"standby.on"`) {
		t.Fatalf("after the prune: %d lines, %q", len(lines), lines[:min(len(lines), 3)])
	}
	if err := os.WriteFile(AuditPath(d.P), []byte(old), AuditMode); err != nil {
		t.Fatal(err)
	}
	if _, err := Do(context.Background(), d, Must("standby.off"), NoArgs{}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(AuditPath(d.P)); !strings.HasPrefix(string(data), old) {
		t.Fatal("a small trail was pruned")
	}
}

// A trail whose oldest line is not a day past the time kept is not read again.
func TestTheLineIsWrittenBeforeThePrune(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	if err := os.MkdirAll(d.P.LogDir, 0o750); err != nil {
		t.Fatal(err)
	}
	line := func(age time.Duration) string {
		return fmt.Sprintf(`{"ts":"%s","op":"standby.on","pad":"%s"}`+"\n", now.Add(-age).Format(auditTime), strings.Repeat("x", 1000))
	}
	content := line(31*24*time.Hour+12*time.Hour) + strings.Repeat(line(40*24*time.Hour), 1100)
	if err := os.WriteFile(AuditPath(d.P), []byte(content), AuditMode); err != nil {
		t.Fatal(err)
	}
	if _, err := Do(context.Background(), d, Must("standby.on"), NoArgs{}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(AuditPath(d.P)); !strings.HasPrefix(string(data), content) || len(data) == len(content) {
		t.Fatal("a trail not due was pruned, or the line was not written")
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes in a read-only directory")
	}
	// due, and the prune fails (its directory cannot take the new file): the line is there, the failure a warning
	content = strings.Repeat(line(33*24*time.Hour), 1100)
	if err := os.WriteFile(AuditPath(d.P), []byte(content), AuditMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d.P.LogDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d.P.LogDir, 0o750) })
	var warned []string
	d.Warn = func(format string, args ...any) { warned = append(warned, fmt.Sprintf(format, args...)) }
	if _, err := Do(context.Background(), d, Must("standby.off"), NoArgs{}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(AuditPath(d.P))
	if !strings.HasPrefix(string(data), content) || !strings.Contains(string(data[len(content):]), `"op":"standby.off"`) {
		t.Fatal("the line was lost with the prune")
	}
	if len(warned) != 1 || !strings.HasPrefix(warned[0], "the audit trail "+AuditPath(d.P)+" was not pruned: ") {
		t.Fatalf("%q", warned)
	}
}

func TestAuditListReadsTheEndOfTheTrail(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	res, err := Do(context.Background(), d, Must("audit.list"), AuditListArgs{})
	if err != nil || len(res.(AuditList).Entries) != 0 {
		t.Fatalf("no trail: %+v %v", res, err)
	}
	for i := range 60 {
		d.Request = fmt.Sprintf("%016x", i)
		if _, err := Do(context.Background(), d, Must("standby.on"), NoArgs{}); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.OpenFile(AuditPath(d.P), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{torn\n")
	_ = f.Close()
	for _, c := range []struct {
		n, count int
		first    string
	}{{0, 50, "000000000000000a"}, {3, 3, "0000000000000039"}, {1000, 60, "0000000000000000"}} {
		res, err := Do(context.Background(), d, Must("audit.list"), AuditListArgs{N: c.n})
		if err != nil {
			t.Fatal(err)
		}
		list := res.(AuditList)
		if len(list.Entries) != c.count || list.Entries[0].ID != c.first || list.Entries[len(list.Entries)-1].ID != "000000000000003b" {
			t.Fatalf("n=%d: %d entries, first %s", c.n, len(list.Entries), list.Entries[0].ID)
		}
	}
	if _, err := Do(context.Background(), d, Must("audit.list"), AuditListArgs{N: 1001}); KindOf(err) != KindBadRequest {
		t.Fatalf("n past its limit: %v", err)
	}
}

func TestOutcomesAndKinds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err     error
		outcome string
		kind    Kind
	}{
		{nil, "ok", KindFailed},
		{Refused("no"), "refused", KindRefused},
		{Conflict("busy"), "refused", KindConflict},
		{BadRequest("bad"), "refused", KindBadRequest},
		{fmt.Errorf("wrapped: %w", Refused("no")), "refused", KindRefused},
		{errors.New("io"), "failed", KindFailed},
	} {
		if got := Outcome(c.err); got != c.outcome {
			t.Errorf("%v: outcome %s", c.err, got)
		}
		if c.err != nil && KindOf(c.err) != c.kind {
			t.Errorf("%v: kind %s", c.err, KindOf(c.err))
		}
	}
}

func TestCLIDepsNameTheAdmin(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	env := map[string]string{"SUDO_USER": "alice"}
	d.S.Getenv = func(k string) string { return env[k] }
	if got := CLIDeps(context.Background(), d.S, d.P, nil).Actor; got.Via != ViaCLI || got.User != "alice" {
		t.Fatalf("%+v", got)
	}
	delete(env, "SUDO_USER")
	r := &systest.FakeRunner{}
	r.On("id", "-un").Prints("bob\n")
	d.S.Runner = r
	if got := CLIDeps(context.Background(), d.S, d.P, nil).Actor; got.User != "bob" {
		t.Fatalf("%+v", got)
	}
	d.S.Runner = &systest.FakeRunner{}
	if got := CLIDeps(context.Background(), d.S, d.P, nil).Actor; got.User != "root" {
		t.Fatalf("%+v", got)
	}
}
