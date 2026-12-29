package diag

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

func treesWorld(t *testing.T, entries ...string) *phase2World {
	t.Helper()
	w := newPhase2World(t)
	for _, name := range append([]string{"o__r"}, entries...) {
		if err := os.MkdirAll(filepath.Join(w.agentsHome(), "workspace", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func TestStraySlotTrees(t *testing.T) {
	// @2 and my__repo's @3 are strays; @4, @x and a file are not slot trees.
	w := treesWorld(t, "o__r@1", "o__r@2", "o__r@4", "o__r@x", "o__my__repo@3")
	w.write("home/abox-agent/workspace/o__r@3", "a file\n", 0o644)
	w.write("home/abox/.local/state/abox/state.json",
		`{"runs":[{"repo":"o/r","issue":1,"slot":1,"phase":"building"},{"repo":"o/r","issue":2,"phase":"waiting"}]}`+"\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkTrees).Checks,
		warn("slot trees", "no run holds o__my__repo@3, o__r@2 in the agents' workspace. Run sudo abox doctor --fix to release them"))

	w = treesWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkTrees).Checks)
	// Slot 0 is the worktree @0 like any slot, and the bare clone o__r (every world has it) is never a stray
	w = treesWorld(t, "o__r@0")
	wantChecks(t, w.checkup((*Doctor).checkTrees).Checks,
		warn("slot trees", "no run holds o__r@0 in the agents' workspace. Run sudo abox doctor --fix to release them"))
	w = treesWorld(t, "o__r@0")
	w.write("home/abox/.local/state/abox/state.json", `{"runs":[{"repo":"o/r","issue":1,"slot":0,"phase":"building"}]}`+"\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkTrees).Checks)
	w = treesWorld(t, "o__r@1")
	wantChecks(t, w.checkup((*Doctor).checkTrees).Checks,
		warn("slot trees", "no run holds o__r@1 in the agents' workspace. Run sudo abox doctor --fix to release them"))

	w = treesWorld(t, "o__r@1")
	w.write("home/abox/.local/state/abox/state.json", "{not json\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkTrees).Checks)
}

func TestFixReleasesStraySlotTrees(t *testing.T) {
	w := treesWorld(t, "o__r@1", "o__r@2", "o__r@3")
	w.write("home/abox/.local/state/abox/state.json", `{"runs":[{"repo":"o/r","issue":1,"slot":2,"phase":"correcting"}]}`+"\n", 0o600)
	var released []string
	w.d.opt.ReleaseSlot = func(repo string, slot int) error {
		released = append(released, repo+"@"+strconv.Itoa(slot))
		if slot == 3 {
			return errors.New("the workspace helper refused: no")
		}
		return nil
	}
	var out bytes.Buffer
	w.d.releaseStrays(Repair{Details: &out, Warn: &out})
	if strings.Join(released, " ") != "o/r@1 o/r@3" {
		t.Fatalf("released %v", released)
	}
	want := "   released the stray slot tree o__r@1\n" +
		"abox: warning: could not release the stray slot tree o__r@3: the workspace helper refused: no\n"
	if out.String() != want {
		t.Fatalf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

// agentd's state is read again before each release, so a slot a run took after the listing is kept.
func TestFixReleasesOnlyWhatNoRunHoldsAtTheRelease(t *testing.T) {
	const state = "home/abox/.local/state/abox/state.json"
	w := treesWorld(t, "o__r@1", "o__r@2", "o__r@3")
	w.write(state, `{"runs":[]}`+"\n", 0o600)
	var released []string
	w.d.opt.ReleaseSlot = func(repo string, slot int) error {
		released = append(released, repo+"@"+strconv.Itoa(slot))
		w.write(state, `{"runs":[{"repo":"o/r","issue":4,"slot":2,"phase":"building"}]}`+"\n", 0o600)
		return nil
	}
	var out bytes.Buffer
	w.d.releaseStrays(Repair{Details: &out, Warn: &out})
	if strings.Join(released, " ") != "o/r@1 o/r@3" {
		t.Fatalf("released %v", released)
	}
	want := "   released the stray slot tree o__r@1\n" +
		"   kept the slot tree o__r@2: a run holds it now\n" +
		"   released the stray slot tree o__r@3\n"
	if out.String() != want {
		t.Fatalf("output:\n%s\nwant:\n%s", out.String(), want)
	}

	w = treesWorld(t, "o__r@1", "o__r@2")
	w.write(state, `{"runs":[]}`+"\n", 0o600)
	released = nil
	w.d.opt.ReleaseSlot = func(repo string, slot int) error {
		released = append(released, repo+"@"+strconv.Itoa(slot))
		w.write(state, "{not json\n", 0o600)
		return nil
	}
	out.Reset()
	w.d.releaseStrays(Repair{Details: &out, Warn: &out})
	if strings.Join(released, " ") != "o/r@1" {
		t.Fatalf("released %v", released)
	}
	want = "   released the stray slot tree o__r@1\n" +
		"abox: warning: agentd's state cannot be read now, so the stray slot trees from o__r@2 onward are left in place\n"
	if out.String() != want {
		t.Fatalf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

// A project's slot folder no run of the project holds is a stray; --fix sends project-release. Slot 0
// is project.NAME@0; a bare project.NAME is no slot.
func TestStrayProjectSlots(t *testing.T) {
	const state = "home/abox/.local/state/abox/state.json"
	w := treesWorld(t, "project.shop", "project.shop@0", "project.shop@1", "project.shop@2", "project.shop@4", "project.Shop", "project.x", "o__r@1")
	w.write(state, `{"runs":[{"repo":"o/r","issue":1,"slot":1,"phase":"building","project":"shop"},`+
		`{"repo":"o/r","issue":2,"slot":2,"phase":"building"}]}`+"\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkTrees).Checks,
		warn("slot trees", "no run holds o__r@1, project.shop@0, project.shop@2 in the agents' workspace. Run sudo abox doctor --fix to release them"))

	var released []string
	w.d.opt.ReleaseSlot = func(repo string, slot int) error {
		released = append(released, repo+"@"+strconv.Itoa(slot))
		return nil
	}
	w.d.opt.ReleaseProjectSlot = func(project string, slot int) error {
		released = append(released, "project "+project+"@"+strconv.Itoa(slot))
		return nil
	}
	var out bytes.Buffer
	w.d.releaseStrays(Repair{Details: &out, Warn: &out})
	if strings.Join(released, " ") != "o/r@1 project shop@0 project shop@2" {
		t.Fatalf("released %v", released)
	}
}

func TestReleaseSlotSpeaksTheHelpersFormat(t *testing.T) {
	dir, err := os.MkdirTemp("", "abx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no unix socket here: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	requests := make(chan string, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			requests <- strings.TrimSpace(line)
			answer := `{"ok":true}`
			if strings.Contains(line, `"slot":3`) {
				answer = `{"error":"the slot is in use"}`
			}
			_, _ = conn.Write([]byte(answer + "\n"))
			_ = conn.Close()
		}
	}()
	ctx := context.Background()
	if err := releaseSlot(ctx, socket, "o/r", 2); err != nil {
		t.Fatal(err)
	}
	if got := <-requests; got != `{"op":"release","repo":"o/r","slot":2}` {
		t.Fatalf("request %s", got)
	}
	if err := releaseSlot(ctx, socket, "o/r", 3); err == nil || err.Error() != "the workspace helper refused: the slot is in use" {
		t.Fatalf("refusal: %v", err)
	}
	<-requests
	if err := releaseProjectSlot(ctx, socket, "shop", 1); err != nil {
		t.Fatal(err)
	}
	if got := <-requests; got != `{"op":"project-release","project":"shop","slot":1}` {
		t.Fatalf("request %s", got)
	}
	if err := releaseSlot(ctx, filepath.Join(dir, "none"), "o/r", 1); err == nil || !strings.HasPrefix(err.Error(), "the workspace helper does not answer") {
		t.Fatalf("no helper: %v", err)
	}
}

// Both slot names take the slots box.SlotMax gives, never a range written beside it: @SlotMax is a slot, @SlotMax+1 is
// not; and the patterns follow another most (SlotMax+2) the same way.
func TestTheSlotNamesFollowSlotMax(t *testing.T) {
	for _, c := range []struct {
		name string
		re   *regexp.Regexp
		at   func(int) *regexp.Regexp
		base string
	}{{"slotTreeName", slotTreeName, slotTreePattern, "o__r"}, {"projectSlotName", projectSlotName, projectSlotPattern, "project.shop"}} {
		for most, re := range map[int]*regexp.Regexp{box.SlotMax: c.re, box.SlotMax + 2: c.at(box.SlotMax + 2)} {
			for k, want := range map[int]bool{0: true, most: true, most + 1: false} {
				if got := re.MatchString(c.base + "@" + strconv.Itoa(k)); got != want {
					t.Errorf("%s with slots 0 to %d: %s@%d matches %v, want %v", c.name, most, c.base, k, got, want)
				}
			}
		}
	}
}
