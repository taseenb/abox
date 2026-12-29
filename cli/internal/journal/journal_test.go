package journal_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/journal"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const (
	head = "journalctl -o json --no-pager --all " +
		"--output-fields=MESSAGE,PRIORITY,_PID,_COMM,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,UNIT,OBJECT_SYSTEMD_UNIT"
	all = " -u abox-opencode.service -u abox-agentd.service -u abox-web.service"
)

func cursor(seq int) string {
	return fmt.Sprintf("s=632d28cecf54408c843f9b7e92642589;i=%x;b=4c0c7d1e2f3a4b5c6d7e8f9012345678;m=%x;t=%x;x=%x",
		seq, 397214264402+seq, 1794995903454958+seq, 0xabc0+seq)
}

func entry(seq int, fields map[string]any) string {
	e := map[string]any{
		"__CURSOR":              cursor(seq),
		"__REALTIME_TIMESTAMP":  fmt.Sprint(1794995903454958 + seq),
		"__MONOTONIC_TIMESTAMP": fmt.Sprint(397214264402 + seq),
		"_SYSTEMD_UNIT":         "abox-agentd.service",
		"SYSLOG_IDENTIFIER":     "agentd-wrapper",
		"_COMM":                 "MainThread",
		"_PID":                  "2936832",
		"PRIORITY":              "6",
		"MESSAGE":               fmt.Sprintf("line %d", seq),
	}
	for k, v := range fields {
		if v == nil {
			delete(e, k)
		} else {
			e[k] = v
		}
	}
	b, err := json.Marshal(e)
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func entries(from, to int) string {
	var b strings.Builder
	for seq := from; seq <= to; seq++ {
		b.WriteString(entry(seq, nil))
	}
	return b.String()
}

func read(t *testing.T, r *systest.FakeRunner, q journal.Query) []journal.Entry {
	t.Helper()
	got, err := journal.Read(context.Background(), r, q)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func follow(t *testing.T, r *systest.FakeRunner, q journal.Query) ([]string, error) {
	t.Helper()
	var seen []string
	err := journal.Follow(context.Background(), r, q, func(ev journal.Event) error {
		switch {
		case ev.Gap && ev.Entry == nil:
			seen = append(seen, "gap")
		case !ev.Gap && ev.Entry != nil:
			seen = append(seen, ev.Entry.Message)
		default:
			t.Fatalf("an event is an entry or a gap: %+v", ev)
		}
		return nil
	})
	return seen, err
}

func TestTheArgumentListsAreJournalctls(t *testing.T) {
	for _, c := range []struct {
		name   string
		follow bool
		q      journal.Query
		want   string
	}{
		{"the last lines", false, journal.Query{Harnesses: ocs, Lines: 100}, head + all + " -n 100"},
		{"some units, in our order", false, journal.Query{Harnesses: ocs, Units: []string{"web", "agentd"}, Lines: 5},
			head + " -u abox-agentd.service -u abox-web.service -n 5"},
		{"follow what comes", true, journal.Query{Harnesses: ocs}, head + all + " -f -n 0"},
		{"the last lines, then follow", true, journal.Query{Harnesses: ocs, Lines: 7}, head + all + " -f -n 7"},
		{"follow after a cursor: the catch-up first", true, journal.Query{Harnesses: ocs, After: cursor(1)},
			head + all + " --after-cursor=" + cursor(1) + " -n 2001"},
	} {
		r := &systest.FakeRunner{}
		r.On("journalctl").Once().Prints("")
		r.On("journalctl").Prints("")
		var err error
		if c.follow {
			_, err = follow(t, r, c.q)
		} else {
			_, err = journal.Read(context.Background(), r, c.q)
		}
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := r.Calls(); len(got) == 0 || got[0] != c.want {
			t.Errorf("%s: calls %q, want first %q", c.name, got, c.want)
		}
	}
}

// With two harnesses, harness reads both units, the default's first, and each line is named by its harness; a harness's
// id reads its unit alone.
func TestTwoHarnessesAreReadAndNamed(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(entry(1, map[string]any{"_SYSTEMD_UNIT": oc}) +
		entry(2, map[string]any{"_SYSTEMD_UNIT": "abox-claude-code.service"}) + entry(3, map[string]any{}))
	got := read(t, r, journal.Query{Harnesses: two, Lines: 3})
	var units []string
	for _, e := range got {
		units = append(units, e.Unit)
	}
	if want := []string{"opencode", "claude-code", "agentd"}; !reflect.DeepEqual(units, want) {
		t.Errorf("units %q, want %q", units, want)
	}
	if want := head + " -u abox-opencode.service -u abox-claude-code.service -u abox-agentd.service -u abox-web.service -n 3"; r.Calls()[0] != want {
		t.Errorf("calls %q, want %q", r.Calls(), want)
	}
	r = &systest.FakeRunner{}
	r.On("journalctl").Prints("")
	read(t, r, journal.Query{Harnesses: two, Units: []string{"claude-code", "web"}, Lines: 1})
	if want := head + " -u abox-claude-code.service -u abox-web.service -n 1"; r.Calls()[0] != want {
		t.Errorf("one harness: calls %q, want %q", r.Calls(), want)
	}
}

func TestEntriesAreDecoded(t *testing.T) {
	long := strings.Repeat("é", 3000) // 6000 bytes: cut at 4096, on a rune boundary
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(entry(1, map[string]any{"MESSAGE": `{"level":"info","msg":"paused"}`}) +
		entry(2, map[string]any{"MESSAGE": []int{104, 105, 255}, "PRIORITY": "3"}) +
		entry(3, map[string]any{"MESSAGE": []any{"first", "second"}, "PRIORITY": nil}) +
		entry(4, map[string]any{"MESSAGE": "red \x1b[31m bell \a", "SYSLOG_IDENTIFIER": nil}) +
		entry(5, map[string]any{"MESSAGE": long, "_PID": nil}) +
		entry(6, map[string]any{"MESSAGE": []any{[]int{104, 105}, "x"}, "SYSLOG_IDENTIFIER": []int{119, 101, 98}}))
	got := read(t, r, journal.Query{Harnesses: ocs, Lines: 6})
	if len(got) != 6 {
		t.Fatalf("%d entries: %+v", len(got), got)
	}
	want := journal.Entry{Cursor: cursor(1), Time: "2026-11-18T09:58:23.454959Z", Unit: "agentd", Ident: "agentd-wrapper",
		PID: 2936832, Priority: 6, Message: `{"level":"info","msg":"paused"}`}
	if got[0] != want {
		t.Errorf("an entry:\n%+v\nwant\n%+v", got[0], want)
	}
	for i, c := range []struct {
		message, ident string
		pid, priority  int
	}{
		{"hi�", "agentd-wrapper", 2936832, 3},
		{"first", "agentd-wrapper", 2936832, 6},
		{"red ?[31m bell ?", "MainThread", 2936832, 6},
		{strings.Repeat("é", 2048) + "…", "agentd-wrapper", 0, 6},
		{"hi", "web", 2936832, 6},
	} {
		e := got[i+1]
		if e.Message != c.message || e.Ident != c.ident || e.PID != c.pid || e.Priority != c.priority {
			t.Errorf("entry %d: %+v, want %+v", i+2, e, c)
		}
	}
	b, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), `{"cursor":"s=`) || !strings.Contains(string(b), `,"time":"2026-11-18T09:58:23.454959Z","unit":"agentd","ident":"agentd-wrapper","pid":2936832,"priority":6,"message":`) {
		t.Errorf("the JSON of an entry: %s", b)
	}
}

func TestPID1sLinesNameTheirUnit(t *testing.T) {
	r := &systest.FakeRunner{}
	pid1 := map[string]any{"_SYSTEMD_UNIT": "init.scope", "SYSLOG_IDENTIFIER": "systemd", "_PID": "1", "_COMM": "systemd"}
	with := func(extra map[string]any) map[string]any {
		m := map[string]any{}
		for k, v := range pid1 {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	r.On("journalctl").Prints(
		entry(1, with(map[string]any{"UNIT": "abox-web.service", "MESSAGE": "Started abox-web.service"})) +
			entry(2, with(map[string]any{"OBJECT_SYSTEMD_UNIT": "abox-opencode.service"})) +
			entry(3, map[string]any{"_SYSTEMD_UNIT": "abox-opencode.service", "UNIT": "abox-web.service"}) +
			entry(4, with(map[string]any{"UNIT": "ssh.service"})) +
			entry(5, map[string]any{"_SYSTEMD_UNIT": nil}))
	got := read(t, r, journal.Query{Harnesses: ocs, Lines: 5})
	var units []string
	for _, e := range got {
		units = append(units, e.Unit)
	}
	if want := []string{"web", "harness", "harness", "", ""}; !reflect.DeepEqual(units, want) {
		t.Errorf("units %q, want %q", units, want)
	}
	if got[0].Ident != "systemd" || got[0].PID != 1 || got[0].Message != "Started abox-web.service" {
		t.Errorf("PID 1's line: %+v", got[0])
	}
}

func TestTheCatchUpIsCapped(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Once().Prints(entries(2, 4))
	r.On("journalctl").Once().Prints(entries(5, 5))
	got, err := follow(t, r, journal.Query{Harnesses: ocs, After: cursor(1)})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"line 2", "line 3", "line 4", "line 5"}; !reflect.DeepEqual(got, want) {
		t.Errorf("seen %q, want %q", got, want)
	}
	want := []string{
		head + all + " --after-cursor=" + cursor(1) + " -n 2001",
		head + all + " --after-cursor=" + cursor(4) + " -f",
	}
	if calls := r.Calls(); !reflect.DeepEqual(calls, want) {
		t.Errorf("calls\n%q\nwant\n%q", calls, want)
	}
	r = &systest.FakeRunner{}
	r.On("journalctl").Once().Prints("")
	r.On("journalctl").Once().Prints(entries(2, 2))
	if got, err := follow(t, r, journal.Query{Harnesses: ocs, After: cursor(1), Units: []string{"web"}}); err != nil || !reflect.DeepEqual(got, []string{"line 2"}) {
		t.Fatalf("seen %q, %v", got, err)
	}
	if calls := r.Calls(); len(calls) != 2 || calls[1] != head+" -u abox-web.service --after-cursor="+cursor(1)+" -f" {
		t.Errorf("calls %q", calls)
	}
}

// A pause past 2000 lines: a gap, the last 1999, then what follows.
func TestAGapIsSaid(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Once().Prints(entries(2, 2002))
	r.On("journalctl").Once().Prints(entries(3002, 5000))
	r.On("journalctl").Once().Prints(entries(5001, 5001))
	got, err := follow(t, r, journal.Query{Harnesses: ocs, After: cursor(1)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != journal.Keep+1 || got[0] != "gap" || got[1] != "line 3002" || got[1999] != "line 5000" || got[2000] != "line 5001" {
		t.Fatalf("%d seen, beginning %q, end %q", len(got), got[:3], got[len(got)-2:])
	}
	want := []string{
		head + all + " --after-cursor=" + cursor(1) + " -n 2001",
		head + all + " -n 1999",
		head + all + " --after-cursor=" + cursor(5000) + " -f",
	}
	if calls := r.Calls(); !reflect.DeepEqual(calls, want) {
		t.Errorf("calls\n%q\nwant\n%q", calls, want)
	}
}

func TestABadCursorNeverReachesJournalctl(t *testing.T) {
	for _, bad := range []string{
		"s=zz", "S=00", "s=00;", ";s=00", "s=", "=00", "s=00 -n 1", "--all", "s=00\n", "s=0x00", "ss=00",
		"s=00;i=" + strings.Repeat("0", 512), // more than 512 bytes
	} {
		r := &systest.FakeRunner{}
		_, err := follow(t, r, journal.Query{Harnesses: ocs, After: bad})
		if !errors.Is(err, journal.ErrBadCursor) || len(r.Calls()) != 0 {
			t.Errorf("%q: %v, calls %q", bad, err, r.Calls())
		}
	}
	if !journal.ValidCursor(cursor(1)) {
		t.Errorf("a real cursor refused: %s", cursor(1))
	}
	r := &systest.FakeRunner{}
	r.On("journalctl").Exits(1).Complains("Failed to seek to cursor: Invalid argument\n")
	if _, err := follow(t, r, journal.Query{Harnesses: ocs, After: "s=00"}); !errors.Is(err, journal.ErrBadCursor) {
		t.Errorf("journalctl's refusal: %v", err)
	}
}

func TestJournalctlFailingIsAnError(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Exits(1).Complains("No journal files were found.\x1b[0m\n")
	_, err := journal.Read(context.Background(), r, journal.Query{Harnesses: ocs, Lines: 3})
	if err == nil || errors.Is(err, journal.ErrBadCursor) || !strings.Contains(err.Error(), "No journal files were found.?[0m") {
		t.Errorf("%v", err)
	}
	r = &systest.FakeRunner{}
	r.On("journalctl").Fails(sys.ErrNotFound)
	if _, err := follow(t, r, journal.Query{Harnesses: ocs}); !errors.Is(err, sys.ErrNotFound) {
		t.Errorf("%v", err)
	}
	if _, err := journal.Read(context.Background(), &systest.FakeRunner{}, journal.Query{Harnesses: ocs, After: cursor(1)}); err == nil {
		t.Errorf("Read after a cursor: no error")
	}
}

func TestASinkErrorEndsTheFollow(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(entries(1, 5))
	stop := errors.New("the peer went away")
	n := 0
	err := journal.Follow(context.Background(), r, journal.Query{Harnesses: ocs, Lines: 5}, func(journal.Event) error {
		n++
		if n == 2 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || n != 2 {
		t.Errorf("%v after %d events", err, n)
	}
}

// A split line is one entry; a line over 1 MiB is said with its cursor; non-JSON is kept as text.
func TestLinesInPiecesAndTooLong(t *testing.T) {
	huge := entry(2, map[string]any{"MESSAGE": strings.Repeat("x", 1<<20+10)})
	out := entry(1, nil) + huge + "not json \x1b\n" + entry(3, nil)
	r := &systest.FakeRunner{}
	r.On("journalctl").Responds(func(c sys.Cmd) sys.Result {
		for i := 0; i < len(out); i += 7777 {
			if _, err := c.Stdout.Write([]byte(out[i:min(i+7777, len(out))])); err != nil {
				return sys.Result{ExitCode: 1}
			}
		}
		return sys.Result{}
	})
	got := read(t, r, journal.Query{Harnesses: ocs, Lines: 4})
	if len(got) != 4 {
		t.Fatalf("%d entries: %+v", len(got), got)
	}
	if got[0].Message != "line 1" || got[3].Message != "line 3" || got[3].Cursor != cursor(3) {
		t.Errorf("the lines around: %+v %+v", got[0], got[3])
	}
	if got[1].Message != "(a journal entry of more than 1 MiB, not shown)" || got[1].Cursor != cursor(2) {
		t.Errorf("the long line: %+v", got[1])
	}
	if got[2].Message != "not json ?" || got[2].Cursor != "" {
		t.Errorf("the text line: %+v", got[2])
	}
}

const instance = "abox-admin@147-8533-3080230_19848317-0.service"

func pid1(unit, message, priority string) map[string]any {
	return map[string]any{"_SYSTEMD_UNIT": "init.scope", "SYSLOG_IDENTIFIER": "systemd", "_PID": "1", "_COMM": "systemd",
		"UNIT": unit, "MESSAGE": message, "PRIORITY": priority}
}

func helperLine(message string) map[string]any {
	return map[string]any{"_SYSTEMD_UNIT": instance, "SYSLOG_IDENTIFIER": "admin-helper", "_PID": "3080231", "_COMM": "abox",
		"MESSAGE": message}
}

func TestTheProxysAndTheHelpersJournals(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints("")
	if _, err := journal.Read(context.Background(), r, journal.Query{Harnesses: ocs, Units: []string{"helper", "web", "secrets-proxy"}, Lines: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Read(context.Background(), r, journal.Query{Harnesses: ocs, Lines: 5}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		head + " -u abox-web.service -u abox-secrets-proxy.* -u abox-admin@*.service -n 5",
		head + all + " -n 5",
	}
	if calls := r.Calls(); !reflect.DeepEqual(calls, want) {
		t.Errorf("calls\n%q\nwant\n%q", calls, want)
	}
	if want := []string{"harness", "agentd", "web"}; !reflect.DeepEqual(journal.Default, want) {
		t.Errorf("the default units %q, want %q", journal.Default, want)
	}
}

// The helper's view: its instances' lines and PID 1's notices and warnings about them; its info lines are left out.
func TestTheHelpersViewLeavesOutPID1sInfoLines(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(
		entry(1, pid1(instance, "Started "+instance+" - abox admin helper (PID 3080231/UID 0).", "6")) +
			entry(2, helperLine("admin serve: journal.read 0123456789abcdef for session 9f86d081")) +
			entry(3, pid1(instance, instance+": Deactivated successfully.", "6")) +
			entry(4, pid1(instance, instance+": Consumed 52ms CPU time, 9.1M memory peak.", "6")) +
			entry(5, pid1(instance, instance+": Main process exited, code=exited, status=1/FAILURE", "5")) +
			entry(6, pid1(instance, instance+": Failed with result 'exit-code'.", "4")) +
			entry(7, pid1("abox-secrets-proxy.service", "Started abox-secrets-proxy.service - abox secrets proxy.", "6")) +
			entry(8, map[string]any{"_SYSTEMD_UNIT": "abox-secrets-proxy.service", "SYSLOG_IDENTIFIER": "secrets-proxy", "_PID": "4121",
				"MESSAGE": "secrets proxy: 2 secret(s) for 1 host name(s), on 127.0.0.1:3129"}) +
			entry(9, pid1("abox-admin@.service", "abox-admin@.service: Template unit reloaded.", "5")))
	got := read(t, r, journal.Query{Harnesses: ocs, Units: []string{"secrets-proxy", "helper"}, Lines: 9})
	var seen []string
	for _, e := range got {
		seen = append(seen, fmt.Sprintf("%s %d %s", e.Unit, e.PID, e.Message))
	}
	want := []string{
		"helper 3080231 admin serve: journal.read 0123456789abcdef for session 9f86d081",
		"helper 1 " + instance + ": Main process exited, code=exited, status=1/FAILURE",
		"helper 1 " + instance + ": Failed with result 'exit-code'.",
		"secrets-proxy 1 Started abox-secrets-proxy.service - abox secrets proxy.",
		"secrets-proxy 4121 secrets proxy: 2 secret(s) for 1 host name(s), on 127.0.0.1:3129",
		"helper 1 abox-admin@.service: Template unit reloaded.",
	}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("seen\n%q\nwant\n%q", seen, want)
	}
}

// Left-out info lines still count: more than Keep after the cursor is a gap.
func TestTheLinesLeftOutCountForTheCatchUp(t *testing.T) {
	left := func(seq int) string { return entry(seq, pid1(instance, instance+": Deactivated successfully.", "6")) }
	var caught strings.Builder
	for seq := 2; seq <= 2002; seq++ {
		if seq%2 == 0 {
			caught.WriteString(left(seq))
		} else {
			caught.WriteString(entry(seq, helperLine(fmt.Sprintf("line %d", seq))))
		}
	}
	r := &systest.FakeRunner{}
	r.On("journalctl").Once().Prints(caught.String())
	r.On("journalctl").Once().Prints(entries(3002, 3003) + left(3004))
	r.On("journalctl").Once().Prints("")
	got, err := follow(t, r, journal.Query{Harnesses: ocs, Units: []string{"helper"}, After: cursor(1)})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"gap", "line 3002", "line 3003"}; !reflect.DeepEqual(got, want) {
		t.Errorf("seen %q, want %q", got, want)
	}
	helper := " -u abox-admin@*.service"
	want := []string{
		head + helper + " --after-cursor=" + cursor(1) + " -n 2001",
		head + helper + " -n 1999",
		head + helper + " --after-cursor=" + cursor(3004) + " -f",
	}
	if calls := r.Calls(); !reflect.DeepEqual(calls, want) {
		t.Errorf("calls\n%q\nwant\n%q", calls, want)
	}
	r = &systest.FakeRunner{}
	r.On("journalctl").Once().Prints(entry(2, helperLine("line 2")) + left(3))
	r.On("journalctl").Once().Prints(left(4) + entry(5, helperLine("line 5")))
	if got, err := follow(t, r, journal.Query{Harnesses: ocs, Units: []string{"helper"}, After: cursor(1)}); err != nil || !reflect.DeepEqual(got, []string{"line 2", "line 5"}) {
		t.Fatalf("seen %q, %v", got, err)
	}
	if calls := r.Calls(); len(calls) != 2 || calls[1] != head+helper+" --after-cursor="+cursor(3)+" -f" {
		t.Errorf("calls %q", calls)
	}
}

// The proxy's and helper's log lines (counts, names, hosts, never a value) pass the masker unchanged.
func TestTheProxysAndTheHelpersLinesThroughTheMask(t *testing.T) {
	lines := []string{
		"secrets proxy: 2 secret(s) for 1 host name(s), on 127.0.0.1:3129",
		"acme/app NPM_TOKEN is not loaded into the proxy. Run sudo abox doctor to check it",
		"2026-11-20T10:12:03Z put NPM_TOKEN into registry.npmjs.org GET /-/whoami",
		"2026-11-20T10:12:04Z refused CONNECT 169.254.169.254:80: a link-local address",
		`2026-11-20T10:12:05Z refused a TLS name "evil.example" inside a CONNECT to registry.npmjs.org`,
		"2026-11-20T10:12:06Z refused uid 1000: only the agents' account and the person's may use the secrets proxy",
		"2026-11-20T10:12:07Z could not reach registry.npmjs.org for GET /-/whoami: dial tcp: i/o timeout",
		"admin serve: journal.read 0123456789abcdef for session 9f86d081884c7d65",
		"admin serve: provider.login 3a5b7c9d1e2f4a6b for session 9f86d081884c7d65",
		`admin serve: refused a request from "run-p8533-i8534.service"`,
		"pam_unix(runuser:session): session opened for user abox-agent(uid=999) by (uid=0)",
		"pam_unix(runuser:session): session closed for user abox-agent",
	}
	var out strings.Builder
	for i, l := range lines {
		out.WriteString(entry(i+1, map[string]any{"MESSAGE": l}))
	}
	value := "ghp_" + strings.Repeat("A1b2", 9)
	out.WriteString(entry(len(lines)+1, map[string]any{"MESSAGE": "put " + value + " into registry.npmjs.org GET /"}))
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(out.String())
	got := read(t, r, journal.Query{Harnesses: ocs, Units: []string{"secrets-proxy", "helper"}, Lines: len(lines) + 1, Mask: mask.Text})
	for i, l := range lines {
		if got[i].Message != l {
			t.Errorf("masked:\n%q\nwant it as it is:\n%q", got[i].Message, l)
		}
	}
	if last := got[len(lines)].Message; strings.Contains(last, value) || !strings.Contains(last, "registry.npmjs.org") {
		t.Errorf("a value in a line: %q", last)
	}
}

func TestParseUnits(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"agentd,harness,web", []string{"harness", "agentd", "web"}},
		// the harness by its manifest's service id too, given as its id
		{"svc", []string{"opencode"}},
		{"web,harness,svc", []string{"harness", "web"}},
		{"web", []string{"web"}},
		{"web,agentd,web", []string{"agentd", "web"}},
		{"helper,secrets-proxy,agentd", []string{"agentd", "secrets-proxy", "helper"}},
		{"session,gateway,web", []string{"web", "gateway", "session"}},
	} {
		if got, err := journal.ParseUnits(c.in, ocs); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q, %v", c.in, got, err)
		}
	}
	for _, bad := range []string{"", "nginx", "svc", "web,", "agentd,sshd", "abox-web.service"} {
		if _, err := journal.ParseUnits(bad, nil); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	// two harnesses: harness is both, a harness's word (id, alias, service) that one alone, at the harnesses' place
	for in, want := range map[string][]string{
		"harness,web":               {"harness", "web"},
		"web,claude":                {"claude-code", "web"},
		"claude-code,svc,agentd":    {"opencode", "claude-code", "agentd"},
		"claude,harness":            {"harness"},
		"opencode,opencode,gateway": {"opencode", "gateway"},
	} {
		if got, err := journal.ParseUnits(in, two); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("two harnesses, %q: %q, %v", in, got, err)
		}
	}
	if _, err := journal.ParseUnits("codex", two); err == nil || !strings.HasSuffix(err.Error(), "session, opencode, claude-code") {
		t.Errorf("an unknown word: %v", err)
	}
	if _, err := journal.Read(context.Background(), &systest.FakeRunner{}, journal.Query{Harnesses: ocs, Units: []string{"sshd"}}); err == nil {
		t.Errorf("an unknown unit read")
	}
}

// A mask rewrites the whole message before the cut: a secret across the cut is never shown in part.
func TestAMaskSeesTheWholeMessage(t *testing.T) {
	long := strings.Repeat("a", journal.MaxMessage-10) + "SECRET-ACROSS-THE-CUT"
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(entry(1, map[string]any{"MESSAGE": long}))
	got, err := journal.Read(context.Background(), r, journal.Query{Harnesses: ocs, Lines: 1, Mask: func(s string) string {
		return strings.ReplaceAll(s, "SECRET-ACROSS-THE-CUT", "[MASKED]")
	}})
	if err != nil || len(got) != 1 || strings.Contains(got[0].Message, "SECRET") || !strings.HasSuffix(got[0].Message, "[MASKED]") {
		t.Errorf("%v %+v", err, got)
	}
}

// The helper masks before cleaning, so the masker sees the line breaks of CR and line or paragraph separators.
func TestTheMaskSeesTheLineBreaksBeforeTheyAreCleaned(t *testing.T) {
	for _, sep := range []string{"\r", " ", " ", "\r\n"} {
		text := "STRIPE=rk_live_51Habc" + sep + "SHOP=abc" + sep + "REGION=eu"
		r := &systest.FakeRunner{}
		r.On("journalctl").Prints(entry(1, map[string]any{"MESSAGE": text}))
		got := read(t, r, journal.Query{Harnesses: ocs, Lines: 1, Mask: mask.Text})
		if len(got) != 1 || strings.Contains(got[0].Message, "rk_live") || got[0].Message != "STRIPE=[MASKED]\nSHOP=[MASKED]\nREGION=[MASKED]" {
			t.Errorf("%q: %+v", sep, got)
		}
	}
}

// an agent's `logger -t` chooses the identifier: it is masked too
func TestTheMaskSeesTheIdentifier(t *testing.T) {
	key := "ghp_" + strings.Repeat("A1b2", 9)
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(entry(1, map[string]any{"SYSLOG_IDENTIFIER": "tool " + key}))
	if got := read(t, r, journal.Query{Harnesses: ocs, Lines: 1, Mask: mask.Text}); len(got) != 1 || got[0].Ident != "tool [MASKED]" {
		t.Errorf("%+v", got)
	}
	r = &systest.FakeRunner{}
	r.On("journalctl").Prints(entry(1, map[string]any{"SYSLOG_IDENTIFIER": "tool " + key}))
	if got := read(t, r, journal.Query{Harnesses: ocs, Lines: 1}); len(got) != 1 || got[0].Ident != "tool "+key {
		t.Errorf("%+v", got)
	}
}

// A 1 MiB entry costs the masker only 16 KiB: 4 KiB are shown and every secret starting there is read whole.
func TestTheMaskReadsAWindowOfALongMessage(t *testing.T) {
	var longest int
	measure := func(s string) string {
		longest = max(longest, len(s))
		return mask.Text(s)
	}
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(entry(1, map[string]any{"MESSAGE": strings.Repeat("a", 512<<10)}) +
		entry(2, map[string]any{"MESSAGE": "TOKEN=" + strings.Repeat("v", 64<<10) + " the rest"}) +
		entry(3, map[string]any{"MESSAGE": strings.Repeat("é", 8<<10) + "z"}))
	got := read(t, r, journal.Query{Harnesses: ocs, Lines: 3, Mask: measure})
	if longest > journal.MaskWindow || journal.MaskWindow < 4*journal.MaxMessage {
		t.Errorf("the mask read %d bytes at most (window %d)", longest, journal.MaskWindow)
	}
	if len(got) != 3 || len(got[0].Message) != journal.MaxMessage+len("…") || got[1].Message != "TOKEN=[MASKED]…" ||
		!strings.HasSuffix(got[2].Message, "é…") || !utf8.ValidString(got[2].Message) {
		t.Errorf("%d entries: %q / %q / …%q", len(got), got[0].Message[:20], got[1].Message, got[2].Message[len(got[2].Message)-10:])
	}
}

// A user unit's lines are read by field matches only (journalctl ANDs a field match with -u), its patterns resolved
// against the journal's units, none another extension's. User terms are the agents': USER_UNIT is the sender's field,
// so only their manager counts; with no uid, only the unit's own lines.
func TestExtMatchesWithAUserUnitAreFieldMatches(t *testing.T) {
	seen := []string{"abox-hook-docker_up-12.service", "abox-hook-docker-x_up-3.service", "abox-docker-x.service", "abox-op-docker_ps-9.service", "ssh.service"}
	got := strings.Join(journal.ExtMatches("docker", nil, []string{"docker.service"}, "1001", seen), " ")
	want := "_SYSTEMD_UNIT=abox-docker.service + _PID=1 UNIT=abox-docker.service + _UID=0 OBJECT_SYSTEMD_UNIT=abox-docker.service" +
		" + _SYSTEMD_UNIT=abox-hook-docker_up-12.service + _PID=1 UNIT=abox-hook-docker_up-12.service + _UID=0 OBJECT_SYSTEMD_UNIT=abox-hook-docker_up-12.service" +
		" + _SYSTEMD_UNIT=abox-op-docker_ps-9.service + _PID=1 UNIT=abox-op-docker_ps-9.service + _UID=0 OBJECT_SYSTEMD_UNIT=abox-op-docker_ps-9.service" +
		" + _UID=1001 _SYSTEMD_USER_UNIT=docker.service + _UID=1001 _COMM=systemd USER_UNIT=docker.service"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := strings.Join(journal.ExtMatches("docker", nil, []string{"docker.service"}, "", seen), " "); !strings.HasSuffix(got, " + _SYSTEMD_USER_UNIT=docker.service") || strings.Contains(got, " USER_UNIT") {
		t.Fatalf("no uid: %s", got)
	}
	if got := strings.Join(journal.ExtMatches("hello", []string{"abox-hello.service"}, nil, "1001", seen), " "); strings.Contains(got, "USER_UNIT") || !strings.HasPrefix(got, "-u abox-hello.service -u abox-hello@*.service") {
		t.Fatalf("no user unit keeps the -u terms: %s", got)
	}
}

// oc: an OpenCode box's harness unit.
const oc = "abox-opencode.service"

// ocs: a box that holds OpenCode alone; two: OpenCode the default and Claude beside it.
var (
	ocs = []journal.HarnessUnit{{ID: "opencode", Unit: oc, Words: []string{"opencode", "svc"}}}
	two = append(slices.Clone(ocs), journal.HarnessUnit{ID: "claude-code", Unit: "abox-claude-code.service", Words: []string{"claude-code", "claude"}})
)

// The harness short name reads the box's harness unit (its manifest's); no harness reads the other units.
func TestTheHarnessesLinesAreItsUnits(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("journalctl").Prints(`{"__CURSOR":"s=1;i=1","MESSAGE":"hi","_SYSTEMD_UNIT":"abox-claude-code.service"}` + "\n")
	got := read(t, r, journal.Query{Harnesses: two[1:], Units: []string{"harness"}, Lines: 1})
	calls := strings.Join(r.Calls(), "\n")
	if !strings.Contains(calls, " -u abox-claude-code.service -n 1") || strings.Contains(calls, "abox-opencode") {
		t.Errorf("calls %s", calls)
	}
	if len(got) != 1 || got[0].Unit != "harness" {
		t.Errorf("entries %+v", got)
	}
	r = &systest.FakeRunner{}
	r.On("journalctl")
	read(t, r, journal.Query{Lines: 1})
	if calls := strings.Join(r.Calls(), "\n"); !strings.Contains(calls, " -u abox-agentd.service -u abox-web.service -n 1") {
		t.Errorf("no harness: calls %s", calls)
	}
}
