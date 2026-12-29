package ops

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/session"
)

// What the box says of itself has nothing in it but what a glance has: the state's titles, links, paths and money of a
// run stay on the box.
func TestAGlanceIsTheBoxInNamesStatesAndCounts(t *testing.T) {
	d, _ := world(t)
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if g := glanceOf(d); !g.Quiet || g.Runs == nil || g.Standby || g.TodayUSD != nil {
		t.Fatalf("a box that says nothing: %+v", g)
	}
	status := box.AgentdStateFile(d.P, "status.json")
	put(status, `{"runs":[{"run_id":"r1","source":"s","thread":"acme/api#7","repo":"acme/api","project":"shop","title":"PRIVATE title","type":"bug","phase":"building","step":"starting building","change":"https://PRIVATE/1","cost_usd":3.25,"started_at":"2026-12-26T10:00:00Z",
		"agents":[{"session":"PRIVATE","agent":"builder","model":"PRIVATE","state":"active"}]},
		{"run_id":"r2","repo":"acme/web","phase":"waiting","waiting":{"reason":"PRIVATE reason"}}],
		"queue":[{"source":"s","thread":"PRIVATE#1","repo":"acme/web"}],"spend_today_usd":4.5,"spend_day":"`+now.UTC().Format("2006-01-02")+`"}`)
	put(d.P.Paused, "")
	dir := box.SessionsDir(d.P.Root)
	for name, p := range map[string]session.Presence{"b": {Harness: "Claude", Repo: "acme/web", StartedAt: "2026-12-26T11:00:00Z"}, "a": {Harness: "OpenCode", Project: "shop", StartedAt: "2026-12-26T10:00:00Z"}} {
		line, _ := json.Marshal(p)
		put(filepath.Join(dir, name+".json"), string(line))
	}
	put(filepath.Join(dir, "broken.json"), "{")
	g := glanceOf(d)
	if !g.Standby || g.Quiet || len(g.Runs) != 2 || g.Runs[0].Agents[0] != (box.GlanceAgent{Role: "builder", State: "active"}) || !g.Runs[1].Waiting ||
		!reflect.DeepEqual(g.Queue, []box.GlanceUnitRef{{Repo: "acme/web"}}) || *g.TodayUSD != 4.5 || len(g.Sessions) != 2 || g.Sessions[0].Harness != "OpenCode" {
		t.Fatalf("%+v", g)
	}
	line, _ := json.Marshal(g)
	if s := string(line); strings.Contains(s, "PRIVATE") || strings.Contains(s, "3.25") || strings.Contains(s, "#") {
		t.Fatalf("%s", s)
	}
	put(status, `{"runs":[],"spend_today_usd":4.5,"spend_day":"2026-01-01"}`)
	if g := glanceOf(d); g.TodayUSD != nil {
		t.Fatalf("another day's spend: %v", *g.TodayUSD)
	}
	put(status, `{"runs":[],"a_key_of_a_newer_agentd":1}`)
	if g := glanceOf(d); !g.Quiet || !g.Standby {
		t.Fatalf("a state that this abox does not read: %+v", g)
	}
	// agentd's account can put anything in its home: a link is not followed, a pipe is not waited for
	put(filepath.Join(d.P.Root, "elsewhere"), `{"runs":[{"run_id":"r1","repo":"acme/api"}]}`)
	for name, plant := range map[string]func() error{
		"link": func() error { return os.Symlink(filepath.Join(d.P.Root, "elsewhere"), status) },
		"pipe": func() error { return syscall.Mkfifo(status, 0o600) },
	} {
		if err := errors.Join(os.Remove(status), plant()); err != nil {
			t.Fatal(err)
		}
		if g := glanceOf(d); !g.Quiet || len(g.Runs) > 0 {
			t.Errorf("a %s was read: %+v", name, g)
		}
	}
}

func TestAGlanceIsSaidAgainWhenItChanges(t *testing.T) {
	d, _ := world(t)
	every := glanceEvery
	glanceEvery = 1e6
	t.Cleanup(func() { glanceEvery = every })
	ctx, cancel := context.WithCancel(t.Context())
	r, w := io.Pipe()
	ended := make(chan Answer, 1)
	go func() {
		ended <- HandleStreamBeat(ctx, d, Must("box.glance"), Request{Args: json.RawMessage(`{}`)}, w, 5e6)
	}()
	lines := bufio.NewScanner(r)
	next := func() (events, beats int) {
		t.Helper()
		for lines.Scan() {
			if !strings.Contains(lines.Text(), `"event"`) {
				beats++
				continue
			}
			return 1, beats
		}
		t.Fatal("it ended")
		return 0, 0
	}
	next()
	if err := os.WriteFile(d.P.Paused, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if next(); !strings.Contains(lines.Text(), `"standby":true`) {
		t.Fatal(lines.Text())
	}
	if !lines.Scan() || !strings.Contains(lines.Text(), `"beat":true`) {
		t.Fatalf("with nothing new, a beat: %s", lines.Text())
	}
	cancel()
	_ = r.Close()
	<-ended
	op := Must("box.glance")
	if op.Write || !op.CLIOnly || !op.NoPage || !op.Root {
		t.Fatalf("%+v", op)
	}
}
