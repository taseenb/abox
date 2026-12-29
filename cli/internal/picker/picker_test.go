package picker

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ui"
)

// fakeCatalog answers as a harness: models whose reference, name or alias holds the query; it records questions.
type fakeCatalog struct {
	mu    sync.Mutex
	asked []string
	fail  error
}

var models = []box.CatalogModel{
	{Ref: "anthropic/claude-opus-5-5", Provider: "anthropic", Name: "Opus", Aliases: []string{"opus"}, Variants: []string{"low", "high"},
		Cost: &box.CatalogCost{Input: 4, Output: 20}, Context: 1048576},
	{Ref: "anthropic/claude-haiku-5-5", Provider: "anthropic", Name: "Haiku", Variants: []string{"low", "high"}, DefaultVariant: "high"},
	{Ref: "deepseek/deepseek-flash", Provider: "deepseek", Name: "Flash", Cost: &box.CatalogCost{Input: 0.15, Output: 0.6}, Context: 1000000},
	{Ref: "acme/coder", Provider: "acme", Name: "Acme coder"},
}

func (f *fakeCatalog) ask(_ context.Context, q box.CatalogQuery) (*box.ModelCatalog, error) {
	f.mu.Lock()
	f.asked = append(f.asked, q.Query)
	f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	c := &box.ModelCatalog{Providers: []box.CatalogProvider{{ID: "anthropic", KeySealed: true}, {ID: "deepseek", SignIn: true}, {ID: "acme", Custom: true}}}
	for _, m := range models {
		text := strings.ToLower(m.Ref + " " + m.Name + " " + strings.Join(m.Aliases, " "))
		if strings.Contains(text, strings.ToLower(q.Query)) {
			c.Models = append(c.Models, m)
		}
	}
	if q.Limit > 0 && len(c.Models) > q.Limit {
		c.Models, c.Next = c.Models[:q.Limit], "x"
	}
	return c, nil
}

func roles() []Role {
	return []Role{
		{Name: "default", Current: "deepseek/deepseek-flash", Price: "0.15/0.6", Key: "sign-in"},
		{Name: "small", Clear: true},
		{Name: "lead", Current: "anthropic/claude-haiku-5-5#low", Clear: true, Price: "no price", Key: "sealed"},
	}
}

func press(k string) tea.KeyPressMsg {
	codes := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft,
		"right": tea.KeyRight, "tab": tea.KeyTab, "backspace": tea.KeyBackspace}
	if c, ok := codes[k]; ok {
		return tea.KeyPressMsg{Code: c}
	}
	if k == "ctrl+c" {
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

// run drives the model with keys, each command run to its end (a batch's each in turn).
func run(m *Model, keys ...string) *Model {
	for _, k := range keys {
		_, cmd := m.Update(press(k))
		settle(m, cmd)
	}
	return m
}

func settle(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.QuitMsg:
	case tea.BatchMsg:
		for _, c := range msg {
			settle(m, c)
		}
	default:
		_, next := m.Update(msg)
		settle(m, next)
	}
}

func typed(s string) []string { return strings.Split(s, "") }

func keys(groups ...[]string) []string {
	var out []string
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

func newModel(f *fakeCatalog, rs []Role) *Model {
	return New(context.Background(), Options{Roles: rs, Ask: f.ask})
}

// The view opens on the roles table and asks the catalog only when a role's search opens, with no words.
func TestTheRolesTableFirst(t *testing.T) {
	f := &fakeCatalog{}
	m := newModel(f, roles())
	screen := m.Screen()
	for _, want := range []string{"▸ default   deepseek/deepseek-flash              0.15/0.6  sign-in", "  small     = default", "  lead      anthropic/claude-haiku-5-5  low      no price  sealed"} {
		if !strings.Contains(screen, want) {
			t.Errorf("no %q:\n%s", want, screen)
		}
	}
	if len(f.asked) != 0 {
		t.Errorf("asked before a search: %q", f.asked)
	}
	run(m, "enter")
	if len(f.asked) != 1 || f.asked[0] != "" || m.pane != paneSearch || !m.roles.Unfocused {
		t.Errorf("the search: %q %v", f.asked, m.pane)
	}
}

// Staged in any order, the changes come back (and are written) in the roles' order; a staged role is marked.
func TestStagedChangesAreSavedInTheRolesOrder(t *testing.T) {
	f := &fakeCatalog{}
	m := newModel(f, roles())
	run(m, "down", "down", "c")                                                 // lead: back to the default
	run(m, keys([]string{"up", "enter"}, typed("flash"), []string{"enter"})...) // small: flash (no variants: staged at once)
	run(m, keys([]string{"up", "enter"}, typed("OPUS"), []string{"enter"})...)  // default: opus (an alias), its variant
	if m.pane != paneVariant || !strings.Contains(m.Screen(), "Variant of anthropic/claude-opus-5-5 for default") {
		t.Fatalf("no variant step:\n%s", m.Screen())
	}
	run(m, "down", "down", "enter")
	screen := m.Screen()
	for _, want := range []string{"3 unsaved", "▸ default ● anthropic/claude-opus-5-5  high         4/20  sealed",
		"  small   ● deepseek/deepseek-flash             0.15/0.6  sign-in", "  lead    ● = default"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the roles lack %q:\n%s", want, screen)
		}
	}
	run(m, "s")
	screen = m.Screen()
	for _, want := range []string{"Save 3 changes", "default  deepseek/deepseek-flash         anthropic/claude-opus-5-5#high",
		"small    = default                       deepseek/deepseek-flash", "lead     anthropic/claude-haiku-5-5#low  = default"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the summary lacks %q:\n%s", want, screen)
		}
	}
	run(m, "enter")
	got := m.Choices()
	if !m.done || len(got) != 3 || got[0] != (Choice{Role: "default", Ref: "anthropic/claude-opus-5-5#high"}) ||
		got[1] != (Choice{Role: "small", Ref: "deepseek/deepseek-flash"}) || got[2] != (Choice{Role: "lead", Clear: true}) {
		t.Errorf("done %v, choices %+v", m.done, got)
	}
	if strings.Join(f.asked, ",") != ",f,fl,fla,flas,flash,,O,OP,OPU,OPUS" {
		t.Errorf("the questions: %q", f.asked)
	}
	if m.View().Content != "" {
		t.Errorf("the view stays after saving:\n%s", m.View().Content)
	}
}

// The role's model now is under the cursor and its variant preselected: choosing them again is no change.
func TestTheSameModelIsNoChangeAndTheVariantNowIsUnderTheCursor(t *testing.T) {
	f := &fakeCatalog{}
	m := run(newModel(f, roles()), "down", "down", "enter")
	if !strings.Contains(m.Screen(), "▸ anthropic/claude-haiku-5-5") {
		t.Errorf("the model now is not under the cursor:\n%s", m.Screen())
	}
	run(m, "enter")
	if !strings.Contains(m.Screen(), "▸ ● low") || !strings.Contains(m.Screen(), "no variant (the model's default: high)") {
		t.Errorf("the variant now is not chosen:\n%s", m.Screen())
	}
	run(m, "enter")
	if len(m.staged) != 0 || m.pane != paneRoles {
		t.Errorf("the same model is a change: %+v", m.staged)
	}
	run(m, "s")
	if !strings.Contains(m.Screen(), "Nothing to save") {
		t.Errorf("an empty summary:\n%s", m.Screen())
	}
	run(m, "enter")
	if !m.left || m.done || m.cancelled {
		t.Errorf("enter on nothing to save: left %v done %v", m.left, m.done)
	}
}

// c clears: small to none (the default's), a role to the default; the default cannot be; a role with none is no change.
func TestClear(t *testing.T) {
	m := newModel(&fakeCatalog{}, roles())
	run(m, "c")
	if len(m.staged) != 0 || !strings.Contains(m.Screen(), "! default cannot be cleared: enter chooses its model") {
		t.Errorf("the default cleared:\n%s", m.Screen())
	}
	run(m, "down")
	if strings.Contains(m.Screen(), "cannot be cleared") {
		t.Errorf("the note stays:\n%s", m.Screen())
	}
	run(m, "c", "down", "c")
	if got := m.Choices(); len(got) != 1 || got[0] != (Choice{Role: "lead", Clear: true}) {
		t.Errorf("choices %+v", got)
	}
	// choosing the model now again takes the change back
	run(m, keys([]string{"enter"}, typed("haiku"), []string{"enter", "down", "enter"})...)
	if len(m.staged) != 0 {
		t.Errorf("not taken back: %+v", m.staged)
	}
}

// Esc goes back to the roles; q leaves at once with nothing staged, else asks; Ctrl-C asks too, a second one leaves.
func TestEscGoesBackAndQuitAsks(t *testing.T) {
	f := &fakeCatalog{}
	m := run(newModel(f, roles()), "enter", "esc")
	if m.pane != paneRoles || m.roles.Unfocused {
		t.Errorf("esc did not go back:\n%s", m.Screen())
	}
	run(m, "q")
	if !m.left || m.cancelled {
		t.Errorf("q with nothing staged: left %v", m.left)
	}
	m = run(newModel(f, roles()), "down", "down", "c", "q")
	if m.pane != paneConfirm || !strings.Contains(m.Screen(), "Discard 1 change?") {
		t.Fatalf("no question:\n%s", m.Screen())
	}
	run(m, "n")
	if m.pane != paneRoles || len(m.staged) != 1 || m.left {
		t.Errorf("keep editing: %v %+v", m.pane, m.staged)
	}
	run(m, "enter", "ctrl+c")
	if m.pane != paneConfirm {
		t.Fatalf("ctrl+c did not ask:\n%s", m.Screen())
	}
	run(m, "tab", "enter")
	if !m.cancelled || m.done || m.View().Content != "" {
		t.Errorf("discarded: cancelled %v done %v", m.cancelled, m.done)
	}
	m = run(newModel(f, roles()), "down", "down", "c", "esc", "ctrl+c")
	if !m.cancelled {
		t.Error("a second ctrl+c did not leave")
	}
}

func TestHelpIsDrawnOverTheScreen(t *testing.T) {
	m := run(newModel(&fakeCatalog{}, roles()), "?")
	if !strings.Contains(m.Screen(), "╭─Keys") || !strings.Contains(m.Screen(), "any key close") {
		t.Errorf("no help:\n%s", m.Screen())
	}
	run(m, "x")
	if m.help || strings.Contains(m.Screen(), "╭─Keys") || m.pane != paneRoles {
		t.Errorf("the help stays:\n%s", m.Screen())
	}
}

// The search says no match, the catalog's error, and that more models match.
func TestTheSearchSaysEmptyErrorAndMore(t *testing.T) {
	f := &fakeCatalog{}
	m := run(newModel(f, roles()), keys([]string{"enter"}, typed("zzz"))...)
	if !strings.Contains(m.Screen(), "  no model matches") {
		t.Errorf("no match:\n%s", m.Screen())
	}
	run(m, "enter")
	if m.pane != paneSearch {
		t.Errorf("enter on no model left the search")
	}
	f.fail = errors.New("the harness is down")
	run(m, "backspace")
	if !strings.Contains(m.Screen(), "! the catalog did not answer: the harness is down") {
		t.Errorf("no error:\n%s", m.Screen())
	}
	f.fail = nil
	m = New(context.Background(), Options{Roles: roles(), Ask: f.ask, Page: 2})
	run(m, "enter")
	if !strings.Contains(m.Screen(), "more models match: type to narrow") {
		t.Errorf("no more:\n%s", m.Screen())
	}
}

func TestAnOlderAnswerIsDropped(t *testing.T) {
	f := &fakeCatalog{}
	m := New(context.Background(), Options{Roles: roles(), Ask: f.ask, Debounce: time.Hour})
	run(m, "enter") // the search opens: asked at once
	first := m.seq
	m.Update(press("f"))
	m.Update(press("l"))
	m.Update(tickMsg{seq: first + 1}) // the first pause's tick: stale
	if !m.pending || !m.asking {
		t.Error("a stale tick ended the wait")
	}
	settle(m, m.ask())
	if !strings.Contains(m.Screen(), "deepseek/deepseek-flash") || strings.Contains(m.Screen(), "acme/coder") {
		t.Errorf("not fl's answer:\n%s", m.Screen())
	}
	m.Update(answerMsg{seq: first, cat: &box.ModelCatalog{Models: models}})
	if strings.Contains(m.Screen(), "acme/coder") {
		t.Error("an older answer replaced the newer one")
	}
	// an answer for a closed search is dropped too
	_, ask := m.Update(press("x"))
	_ = ask
	run(m, "esc")
	m.Update(answerMsg{seq: m.seq - 1, cat: &box.ModelCatalog{Models: models}})
	if m.pane != paneRoles || m.asking {
		t.Errorf("a closed search's answer: %v %v", m.pane, m.asking)
	}
}

// Enter typed before the search's pause acts on the search's answer, not the list before it.
func TestEnterRightAfterTypingActsOnTheAnswer(t *testing.T) {
	f := &fakeCatalog{}
	m := New(context.Background(), Options{Roles: roles()[1:2], Ask: f.ask, Debounce: time.Hour})
	run(m, "enter")
	for _, r := range "flash" {
		m.Update(press(string(r)))
	}
	_, cmd := m.Update(press("enter"))
	settle(m, cmd)
	if got := m.Choices(); len(got) != 1 || got[0].Ref != "deepseek/deepseek-flash" || m.pane != paneRoles {
		t.Errorf("Enter did not choose flash: %+v\n%s", got, m.Screen())
	}
	// Enter while the question is out asks nothing more: it waits, and acts after the choice (opus asks its variant;
	// the second Enter takes its first option, no variant)
	run(m, "enter")
	m.Update(press("o"))
	_, ask := m.Update(press("enter"))
	if !m.enterDue || ask == nil {
		t.Fatal("enter during the pause did not ask")
	}
	m.Update(press("enter"))
	asked := len(f.asked)
	settle(m, ask)
	if got := m.Choices(); len(f.asked) != asked+1 || m.pane != paneRoles || len(got) != 1 || got[0].Ref != "anthropic/claude-opus-5-5" {
		t.Errorf("asked %q, pane %v, choices %+v", f.asked, m.pane, got)
	}
}

// Keys typed while Enter waits on its answer act after its choice, in their order (a person typing ahead); Esc stops
// the wait at once and drops them, and a failed answer drops them too.
func TestKeysTypedAheadOfTheAnswerActAfterTheChoice(t *testing.T) {
	f := &fakeCatalog{}
	m := New(context.Background(), Options{Roles: roles()[1:2], Ask: f.ask, Debounce: time.Hour})
	run(m, "enter")
	for _, r := range "flash" {
		m.Update(press(string(r)))
	}
	_, ask := m.Update(press("enter"))
	m.Update(press("s")) // before the answer: not a search for "flashs"
	if m.input.Value() != "flash" || !m.enterDue || len(m.held) != 1 {
		t.Fatalf("the key typed ahead: input %q, due %v, held %d", m.input.Value(), m.enterDue, len(m.held))
	}
	settle(m, ask)
	if got := m.Choices(); len(got) != 1 || got[0].Ref != "deepseek/deepseek-flash" || m.pane != paneSummary || len(m.held) != 0 {
		t.Fatalf("choices %+v, pane %v, held %d\n%s", got, m.pane, len(m.held), m.Screen())
	}

	// a whole search typed ahead: the replayed Enter opens it, its keys wait again for its own answer
	m = New(context.Background(), Options{Roles: roles()[:2], Ask: f.ask, Debounce: time.Hour})
	run(m, "enter")
	for _, r := range "flash" {
		m.Update(press(string(r)))
	}
	_, ask = m.Update(press("enter"))
	for _, k := range keys([]string{"down", "enter"}, typed("opus"), []string{"enter", "down", "enter"}) {
		m.Update(press(k))
	}
	m.Update(ask()) // the answer alone: the replayed typing's pauses (an hour) are not waited for
	if m.pane != paneSearch || !m.enterDue || m.input.Value() != "opus" || len(m.held) != 2 {
		t.Fatalf("the second search: pane %v, due %v, input %q, held %d", m.pane, m.enterDue, m.input.Value(), len(m.held))
	}
	settle(m, m.ask())
	if got := m.Choices(); len(got) != 1 || got[0].Ref != "anthropic/claude-opus-5-5#low" || m.pane != paneRoles {
		t.Fatalf("choices %+v, pane %v\n%s", got, m.pane, m.Screen())
	}

	// Esc while Enter waits leaves the search at once; the answer and the keys typed ahead are dropped
	m = New(context.Background(), Options{Roles: roles()[1:2], Ask: f.ask, Debounce: time.Hour})
	run(m, "enter")
	m.Update(press("f"))
	_, ask = m.Update(press("enter"))
	m.Update(press("s"))
	m.Update(press("esc"))
	settle(m, ask)
	if m.pane != paneRoles || len(m.Choices()) != 0 || len(m.held) != 0 {
		t.Fatalf("esc: pane %v, choices %+v, held %d", m.pane, m.Choices(), len(m.held))
	}

	// a failed answer chooses nothing, and the keys typed ahead are dropped with it
	run(m, "enter")
	m.Update(press("f"))
	f.fail = errors.New("the harness is down")
	_, ask = m.Update(press("enter"))
	m.Update(press("s"))
	settle(m, ask)
	f.fail = nil
	if m.pane != paneSearch || m.input.Value() != "f" || !m.failed || len(m.held) != 0 {
		t.Fatalf("failed: pane %v, input %q, failed %v, held %d", m.pane, m.input.Value(), m.failed, len(m.held))
	}
}

// The spinner turns while a question is out, one clock at a time, and stops with the answer.
func TestTheSpinnerTurnsWhileAsking(t *testing.T) {
	m := newModel(&fakeCatalog{}, roles())
	m.spin = time.Millisecond
	_, cmd := m.Update(press("enter"))
	if _, ok := cmd().(tea.BatchMsg); !ok || !m.spinning {
		t.Fatalf("no spinner with the question")
	}
	if _, again := m.Update(press("x")); again == nil || m.spinner() != nil {
		t.Error("a second clock")
	}
	_, next := m.Update(spinMsg{})
	if m.frame != 1 || next == nil || !strings.Contains(m.Screen(), "⠙ searching") {
		t.Errorf("frame %d:\n%s", m.frame, m.Screen())
	}
	m.asking = false
	if _, next := m.Update(spinMsg{}); next != nil || m.spinning {
		t.Error("the spinner turns on without a question")
	}
}

func TestRunOnAFakeTerminal(t *testing.T) {
	f := &fakeCatalog{}
	in := &slowReader{data: []byte("\rhaiku\r\x1b[B\r\x1b[Bs\r")}
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), hangBound)
	defer cancel()
	got, err := Run(ctx, ui.Term{In: in, Out: &out, Terminal: true}, Options{Roles: []Role{{Name: "default", Current: "deepseek/deepseek-flash"}},
		Ask: f.ask})
	if err != nil || len(got) != 1 || got[0].Ref != "anthropic/claude-haiku-5-5#low" {
		t.Fatalf("%+v %v\n%s", got, err, out.String())
	}
}

// Without a terminal the view is not drawn and nothing is read: the selection runner's ui.ErrNoTerminal.
func TestRunWithoutATerminalDrawsNothing(t *testing.T) {
	f := &fakeCatalog{}
	var out bytes.Buffer
	got, err := Run(context.Background(), ui.Term{In: strings.NewReader("\r"), Out: &out}, Options{Roles: roles(), Ask: f.ask})
	if !errors.Is(err, ui.ErrNoTerminal) || got != nil || out.Len() != 0 || len(f.asked) != 0 {
		t.Fatalf("%+v %v %q %v", got, err, out.String(), f.asked)
	}
}

// Enter typed before a search's answer, when the search fails, chooses nothing and says so; Enter asks again.
func TestEnterOnAFailedSearchSaysSoAndChoosesNothing(t *testing.T) {
	f := &fakeCatalog{}
	m := New(context.Background(), Options{Roles: roles()[1:2], Ask: f.ask, Debounce: time.Hour})
	run(m, "enter")
	for _, r := range "flash" {
		m.Update(press(string(r)))
	}
	f.fail = errors.New("the harness is down")
	_, cmd := m.Update(press("enter"))
	settle(m, cmd)
	if m.pane != paneSearch || len(m.Choices()) != 0 || m.enterDue ||
		!strings.Contains(m.Screen(), "! nothing was chosen, because the search failed. Press enter to search again") {
		t.Fatalf("pane %v, choices %+v:\n%s", m.pane, m.Choices(), m.Screen())
	}
	f.fail = nil
	run(m, "enter")
	if got := m.Choices(); len(got) != 1 || got[0].Ref != "deepseek/deepseek-flash" || m.pane != paneRoles {
		t.Fatalf("enter did not ask again: %+v\n%s", got, m.Screen())
	}
	if strings.Contains(m.Screen(), "nothing was chosen") {
		t.Errorf("the line stays:\n%s", m.Screen())
	}
}

// slowReader gives one byte at a time after a short pause, as a person types.
type slowReader struct {
	data []byte
	at   int
}

func (r *slowReader) Read(p []byte) (int, error) {
	if r.at >= len(r.data) {
		select {} // a terminal stays open; the program quits on its own
	}
	time.Sleep(20 * time.Millisecond)
	p[0] = r.data[r.at]
	r.at++
	return 1, nil
}

func TestTheWords(t *testing.T) {
	if CostText(nil) != "no price" || CostText(&box.CatalogCost{Input: 0.15, Output: 0.6}) != "0.15/0.6" ||
		PriceText(&box.CatalogCost{Input: 4, Output: 20}) != "$4 in / $20 out per 1M tokens" {
		t.Error("the price")
	}
	if KeyWord(true, true) != "sealed" || KeyWord(false, true) != "sign-in" || KeyWord(false, false) != "no key" {
		t.Error("the key")
	}
}

// A paste in the search field searches for it, as typing does; on the roles table it does nothing.
func TestAPasteSearches(t *testing.T) {
	f := &fakeCatalog{}
	m := New(context.Background(), Options{Roles: roles()[1:2], Ask: f.ask, Debounce: time.Hour})
	if _, cmd := m.Update(tea.PasteMsg{Content: "flash"}); cmd != nil || m.pane != paneRoles {
		t.Fatal("a paste on the roles table acted")
	}
	run(m, "enter")
	_, cmd := m.Update(tea.PasteMsg{Content: "fla\nsh"})
	if m.input.Value() != "flash" || cmd == nil {
		t.Fatalf("the paste: %q, cmd %v", m.input.Value(), cmd != nil)
	}
	_, cmd = m.Update(press("enter"))
	settle(m, cmd)
	if got := m.Choices(); len(got) != 1 || got[0].Ref != "deepseek/deepseek-flash" {
		t.Errorf("Enter after the paste did not choose flash: %+v\n%s", got, m.Screen())
	}
}

// hangBound: the test ends at this bound only when a bug leaves its fake terminal waiting. Under the battery's load 20
// s cancelled tests that pass, so the bound is a minute and a half.
const hangBound = 90 * time.Second
