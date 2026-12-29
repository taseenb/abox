package ops

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// proposing: an answer whose text gives one listed command in a block of its own.
const proposingText = "Make OpenCode the harness of runs:\n\n```sh\n" +
	"sudo abox harness default opencode\n```\n"

// An answer's proposals come with it from either operation, read from the box's masked text; the audit line
// counts them, never says them.
func TestAnAnswerCarriesItsProposals(t *testing.T) {
	body, _ := json.Marshal(map[string]any{"text": proposingText, "model": "acme/big", "costUSD": 0.01, "unpriced": false})
	w := askWorld(t, &askHarness{status: 200, body: string(body)}, `{"default": "acme/big"}`)
	a, line := w.askWhole(`{"question":"` + askQuestion + `"}`)
	if !a.OK {
		t.Fatal(line)
	}
	got := a.Result.(*AskAnswer).Proposals
	if len(got) != 1 || got[0].Op != "harness.default" || !strings.Contains(line, `"proposals":[{"kind":"harness"`) {
		t.Fatalf("the answer's proposals %+v (%s)", got, line)
	}

	f := &streamHarness{events: []string{streamDelta(proposingText[:20]), streamDelta(proposingText[20:]),
		streamEvent("answer", `{"model":"acme/big","costUSD":0.01,"unpriced":false}`)}}
	serveAs(t, f)
	out := newLines()
	if s := w.askStream(context.Background(), `{"question":"`+askQuestion+`"}`, out); !s.OK {
		t.Fatalf("the stream: %s", s.Line())
	}
	events := streamEvents(t, out.all())
	last := events[len(events)-1].Answer
	if last == nil || len(last.Proposals) != 1 || last.Proposals[0].Command != "abox harness default opencode" {
		t.Fatalf("the stream's answer %+v", last)
	}
	for _, e := range events[:len(events)-1] {
		if e.Answer != nil {
			t.Fatalf("a delta of another form: %+v", e)
		}
	}
	entries := w.audit()
	if len(entries) != 2 {
		t.Fatalf("%d audit lines", len(entries))
	}
	for _, e := range entries {
		if e.Args["proposals"] != float64(1) || strings.Contains(fmtArgs(e.Args), "harness default") {
			t.Errorf("%s's audit line: %+v", e.Op, e.Args)
		}
	}
}

// An answer that proposes nothing says nothing of proposals.
func TestAnAnswerWithoutProposalsSaysNoneOfThem(t *testing.T) {
	t.Parallel()
	w2 := askWorld(t, &askHarness{status: 200, body: answered}, `{"default": "acme/big"}`)
	if a, line := w2.askWhole(`{"question":"` + askQuestion + `"}`); !a.OK || strings.Contains(line, "proposals") {
		t.Errorf("no proposal: %s", line)
	}
	if e := w2.audit(); len(e) != 1 || e[0].Args["proposals"] != nil {
		t.Errorf("no proposal's audit line: %+v", e)
	}
}

func fmtArgs(m map[string]any) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// A change applied from an answer's proposal says so in its audit line: via "ask", its actor still the
// admin on the command line or the web's session.
func TestAProposalsApplyIsAuditedViaAsk(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	ran := 0
	proposed := &Op{Name: "local.proposed", Write: true, Proposed: true, Timeout: time.Second, Decode: strict[NoArgs],
		Run: func(context.Context, Deps, any) (any, error) { ran++; return map[string]bool{"done": true}, nil }}
	d.Actor.Ask = true
	if _, err := Do(context.Background(), d, proposed, NoArgs{}); err != nil {
		t.Fatal(err)
	}
	d.Actor = Actor{Via: ViaWeb, Session: "deadbeef", LoginAt: now, Ask: true}
	if _, err := Do(context.Background(), d, proposed, NoArgs{}); err != nil {
		t.Fatal(err)
	}
	lines := auditLines(t, d)
	actor := func(i int) map[string]any { a, _ := lines[i]["actor"].(map[string]any); return a }
	if ran != 2 || len(lines) != 2 || lines[0]["via"] != "ask" || actor(0)["user"] != "tester" || lines[1]["via"] != "ask" ||
		actor(1)["session"] != "deadbeef" || actor(1)["user"] != nil {
		t.Fatalf("ran %d: %+v", ran, lines)
	}
}

// Only an operation a proposal may name runs for an answer's proposal: any other is refused, unrun, and
// its refusal audited via "ask".
func TestAnOperationNoProposalNamesIsRefusedToAnAsk(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	d.Actor = Actor{Via: ViaWeb, Session: "deadbeef", LoginAt: now, Ask: true}
	_, err := Do(context.Background(), d, Must("standby.on"), NoArgs{})
	if KindOf(err) != KindRefused || err.Error() != "standby.on is not a change an answer may propose" {
		t.Fatalf("%v", err)
	}
	if _, serr := os.Stat(d.P.Paused); !os.IsNotExist(serr) {
		t.Errorf("paused: %v", serr)
	}
	lines := auditLines(t, d)
	if len(lines) != 1 || lines[0]["op"] != "standby.on" || lines[0]["via"] != "ask" || lines[0]["outcome"] != "refused" {
		t.Errorf("%+v", lines)
	}
}

// A streaming operation is no change an answer may propose either: a request marked ask, as
// `admin op --ask NAME` sends one, is refused before it runs.
func TestAStreamIsRefusedToAnAsk(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	d = webDeps(d)
	d.Actor.Ask = true
	ran := false
	op := &Op{Name: "x.follow", Timeout: time.Minute, Decode: strict[NoArgs],
		Stream: func(context.Context, Deps, any, func(any) error) error { ran = true; return nil }}
	a := HandleStream(context.Background(), d, op, Request{ID: goodID, Args: json.RawMessage(`{}`)}, newLines())
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != "x.follow is not a change an answer may propose" || ran {
		t.Errorf("%s (ran %v)", a.Line(), ran)
	}
}

// The catalog's Proposed operations are those a proposal can name: the parser's verbs' and skills.write.
func TestTheProposedOperationsAreTheProposalsOwn(t *testing.T) {
	t.Parallel()
	want := []string{"skills.write"}
	for _, v := range proposalVerbs {
		want = append(want, v.op)
	}
	var got []string
	for _, op := range Catalog() {
		if op.Proposed {
			got = append(got, op.Name)
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("Proposed %v, the proposals' %v", got, want)
	}
}

// A root-equivalent extension is never added from an answer: ext.add for an answer's proposal
// refuses it at its plan, whatever its origin, so neither client offers an Apply; a lesser one still plans.
func TestARootEquivalentExtensionIsRefusedToAnAsk(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.installed("")
	asked := func(args string) (Answer, string) {
		t.Helper()
		line := `{"v":1,"id":"0123456789abcdef","op":"ext.add","args":` + args +
			`,"actor":{"session":"0123abcd","login_at":"` + w.d.Actor.LoginAt.Format(time.RFC3339) + `","ask":true}}`
		req, o, login, err := ParseRequest([]byte(line), Lookup)
		if err != nil {
			t.Fatal(err)
		}
		a := Handle(context.Background(), WebDeps(w.d, req, login), o, req)
		return a, string(a.Line())
	}
	for _, id := range []string{"docker", "hindsight"} {
		for _, step := range []string{"plan", "apply"} {
			a, line := asked(`{"id":"` + id + `","step":"` + step + `"}`)
			want := id + " is root-equivalent, so abox does not add it from an answer. Run abox ext add " + id +
				" yourself to read what it may do"
			if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != want {
				t.Errorf("%s's %s: %s", id, step, line)
			}
		}
	}
	if got := w.extensions(); strings.Contains(got, "docker") || strings.Contains(got, "hindsight") {
		t.Errorf("added from an answer: %s", got)
	}
	if a, line := asked(`{"id":"mise","step":"plan"}`); !a.OK || a.Result.(*Planned).Digest == "" {
		t.Errorf("mise from an answer: %s", line)
	}
	var refused int
	for _, e := range w.audit() {
		if e.Op == "ext.add" && e.Outcome == "refused" {
			refused++
		}
	}
	if refused != 4 {
		t.Errorf("%d refusals audited: %+v", refused, w.audit())
	}
	// typed, docker still plans
	if a, line := w.ask("ext.add", `{"id":"docker","step":"plan"}`); !a.OK {
		t.Errorf("docker typed: %s", line)
	}
}
