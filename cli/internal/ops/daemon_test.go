package ops

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

// standby.on keeps a STANDBY file already there: its time is when the standby began, and both switches
// say it; standby.off without a file has none.
func TestStandbyOnKeepsItsStartAndSaysIt(t *testing.T) {
	d, _ := world(t)
	if err := os.WriteFile(d.P.Paused, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	began := time.Date(2026, 11, 10, 7, 0, 0, 0, time.UTC)
	if err := os.Chtimes(d.P.Paused, began, began); err != nil {
		t.Fatal(err)
	}
	res, err := Do(context.Background(), d, Must("standby.on"), NoArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if sw := res.(Switched); !sw.Standby || sw.Since != "2026-11-10T07:00:00Z" {
		t.Fatalf("standby on again: %+v", sw)
	}
	info, err := os.Stat(d.P.Paused)
	if err != nil || !info.ModTime().Equal(began) || info.Mode().Perm() != 0o644 || info.Size() != 0 {
		t.Fatalf("the file was not kept: %v %v", info, err)
	}
	res, err = Do(context.Background(), d, Must("standby.off"), NoArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(res); string(out) != `{"standby":false,"file":"`+d.P.Paused+`","since":"2026-11-10T07:00:00Z"}` {
		t.Fatalf("standby off: %s", out)
	}
	res, err = Do(context.Background(), d, Must("standby.off"), NoArgs{})
	if out, _ := json.Marshal(res); err != nil || string(out) != `{"standby":false,"file":"`+d.P.Paused+`"}` {
		t.Fatalf("standby off with no file: %s %v", out, err)
	}
	res, err = Do(context.Background(), d, Must("standby.on"), NoArgs{})
	if sw := res.(Switched); err != nil || sw.Since == "" {
		t.Fatalf("a new standby: %+v %v", sw, err)
	}
}

// sources.skip sends agentd's skip with no task, answers its sources and is audited; queued is an answer too.
func TestSourcesSkipAsksAgentdAndIsAudited(t *testing.T) {
	answer := `{"answer":"done","skipped":[{"source":"github","at":"2026-11-10T07:00:00.000Z"},{"source":"mail"}]}`
	seen := fakeControl(t, func(*http.Request, map[string]any) (int, string) { return 200, answer })
	d, _ := world(t)
	res, err := Do(context.Background(), d, Must("sources.skip"), NoArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(res); string(out) != answer {
		t.Fatalf("the answer: %s", out)
	}
	sent, _ := json.Marshal((*seen)[0])
	if want := `{"body":{"verb":"skip","via":"cli"},"method":"POST","path":"/control"}`; string(sent) != want {
		t.Fatalf("sent %s\nwant %s", sent, want)
	}
	lines := auditLines(t, d)
	if len(lines) != 1 || lines[0]["op"] != "sources.skip" || lines[0]["outcome"] != "ok" || lines[0]["via"] != "cli" {
		t.Fatalf("the audit: %v", lines)
	}
	answer = `{"answer":"queued","why":"agentd is busy. It acts on this at its next tick, unless it restarts first."}`
	d.Actor.Via = ViaWeb
	res, err = Do(context.Background(), d, Must("sources.skip"), NoArgs{})
	if out, _ := json.Marshal(res); err != nil || string(out) != `{"answer":"queued","why":"agentd is busy. It acts on this at its next tick, unless it restarts first.","skipped":[]}` {
		t.Fatalf("queued: %s %v", out, err)
	}
	if body, _ := json.Marshal((*seen)[1]["body"]); string(body) != `{"verb":"skip","via":"web"}` {
		t.Fatalf("the web's: %s", body)
	}
	answer = `{"answer":"accepted"}`
	if _, err := Do(context.Background(), d, Must("sources.skip"), NoArgs{}); err == nil {
		t.Fatal("an answer that is not done or queued was taken")
	}
}
