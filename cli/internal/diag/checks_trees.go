package diag

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
)

// slotTreeName: `<owner>__<name>@k`, k 0 to box.SlotMax (every slot a worktree); a bare `<owner>__<name>` is
// the clone, never a slot. A repository owner has no underscore, so the first `__` splits it.
var slotTreeName = slotTreePattern(box.SlotMax)

// projectSlotName: a project's slot, `project.NAME@k`, k 0 to box.SlotMax (NAME as an extension's id).
// A bare `project.NAME` is no slot, so it is never released as one.
var projectSlotName = projectSlotPattern(box.SlotMax)

func slotTreePattern(max int) *regexp.Regexp {
	return regexp.MustCompile(`^([A-Za-z0-9.-]+)__([A-Za-z0-9_.-]+)@` + slotRange(max) + `$`)
}

func projectSlotPattern(max int) *regexp.Regexp {
	return regexp.MustCompile(`^project\.([a-z][a-z0-9-]{1,31})@` + slotRange(max) + `$`)
}

// slotRange: a slot's number, 0 to max, as a group (never a range written by hand beside box.SlotMax).
func slotRange(max int) string {
	ks := make([]string, max+1)
	for k := range ks {
		ks[k] = strconv.Itoa(k)
	}
	return "(" + strings.Join(ks, "|") + ")"
}

// strayTree: a repository's slot tree, or a project's slot (Project set, Repo empty).
type strayTree struct {
	Name, Repo, Project string
	Slot                int
}

func (t strayTree) key() string {
	if t.Project != "" {
		return heldProjectKey(t.Project, t.Slot)
	}
	return t.Repo + "@" + strconv.Itoa(t.Slot)
}

func heldProjectKey(project string, slot int) string {
	return "project:" + project + "@" + strconv.Itoa(slot)
}

// strayTrees lists the workspace before it reads the state, so a run that takes a slot meanwhile is seen holding it.
func (d *Doctor) strayTrees() (strays []strayTree, ok bool) {
	entries, err := d.s.FS.ReadDir(d.ab.Agents().Workspace())
	if err != nil {
		return nil, true
	}
	var found []strayTree
	for _, entry := range entries {
		if p := projectSlotName.FindStringSubmatch(entry.Name()); p != nil && entry.IsDir() {
			slot, _ := strconv.Atoi(p[2])
			found = append(found, strayTree{Name: entry.Name(), Project: p[1], Slot: slot})
			continue
		}
		m := slotTreeName.FindStringSubmatch(entry.Name())
		if m == nil || !entry.IsDir() {
			continue
		}
		slot, _ := strconv.Atoi(m[3])
		found = append(found, strayTree{Name: entry.Name(), Repo: m[1] + "/" + m[2], Slot: slot})
	}
	if len(found) == 0 {
		return nil, true
	}
	held, ok := d.heldSlots()
	if !ok {
		return nil, false
	}
	for _, tree := range found {
		if !held[tree.key()] {
			strays = append(strays, tree)
		}
	}
	sort.Slice(strays, func(i, j int) bool { return strays[i].Name < strays[j].Name })
	return strays, true
}

func (d *Doctor) heldSlots() (map[string]bool, bool) {
	data, state := d.readAccountFile(box.AgentdStateFile(d.p, "state.json"))
	held := map[string]bool{}
	switch state {
	case fileStateMissing:
		return held, true
	case fileStateOK:
	default:
		return nil, false
	}
	var doc struct {
		Runs []struct {
			Repo    string `json:"repo"`
			Project string `json:"project"`
			Slot    *int   `json:"slot"`
			Phase   string `json:"phase"`
		} `json:"runs"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil, false
	}
	for _, run := range doc.Runs {
		if run.Phase == "waiting" {
			continue
		}
		slot := 0
		if run.Slot != nil {
			slot = *run.Slot
		}
		// a project's run holds a slot of its project, not of its repository
		if run.Project != "" {
			held[heldProjectKey(run.Project, slot)] = true
		} else {
			held[run.Repo+"@"+strconv.Itoa(slot)] = true
		}
	}
	return held, true
}

func (d *Doctor) checkTrees() {
	strays, ok := d.strayTrees()
	if !ok || len(strays) == 0 {
		return
	}
	names := make([]string, len(strays))
	for i, tree := range strays {
		names[i] = tree.Name
	}
	d.warn("slot trees", "no run holds "+strings.Join(names, ", ")+" in the agents' workspace. Run sudo abox doctor --fix to release them")
}

// releaseStrays: agentd may start a run in a stray's slot meanwhile, so the state is read again before each release.
// Each release is a repair's line; a tree a run holds now is kept, a detail.
func (d *Doctor) releaseStrays(r Repair) {
	strays, ok := d.strayTrees()
	if !ok {
		return
	}
	release := d.opt.ReleaseSlot
	if release == nil {
		release = func(repo string, slot int) error { return releaseSlot(d.ctx, box.WorkspaceSocket, repo, slot) }
	}
	releaseProject := d.opt.ReleaseProjectSlot
	if releaseProject == nil {
		releaseProject = func(project string, slot int) error {
			return releaseProjectSlot(d.ctx, box.WorkspaceSocket, project, slot)
		}
	}
	for _, tree := range strays {
		held, ok := d.heldSlots()
		if !ok {
			r.warn("agentd's state cannot be read now, so the stray slot trees from %s onward are left in place", tree.Name)
			return
		}
		if held[tree.key()] {
			fmt.Fprintf(r.Details, "   kept the slot tree %s: a run holds it now\n", tree.Name)
			continue
		}
		r.step("Releasing the stray slot tree "+tree.Name, func() (bool, string) {
			var err error
			if tree.Project != "" {
				err = releaseProject(tree.Project, tree.Slot)
			} else {
				err = release(tree.Repo, tree.Slot)
			}
			if err != nil {
				r.warn("could not release the stray slot tree %s: %v", tree.Name, err)
				return false, "Could not fix: the stray slot tree " + tree.Name
			}
			fmt.Fprintf(r.Details, "   released the stray slot tree %s\n", tree.Name)
			return true, "Fixed: released the stray slot tree " + tree.Name
		})
	}
}

func releaseSlot(ctx context.Context, socket, repo string, slot int) error {
	return helperOK(ctx, socket, map[string]any{"op": "release", "repo": repo, "slot": slot})
}

// releaseProjectSlot: every member worktree of the project's slot removed, then its folder.
func releaseProjectSlot(ctx context.Context, socket, project string, slot int) error {
	return helperOK(ctx, socket, map[string]any{"op": "project-release", "project": project, "slot": slot})
}

func helperOK(ctx context.Context, socket string, message map[string]any) error {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("the workspace helper does not answer: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	request, _ := json.Marshal(message)
	if _, err := conn.Write(append(request, '\n')); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(conn, 64<<10)).ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("the workspace helper did not finish: %w", err)
	}
	var answer struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(line, &answer); err != nil {
		return fmt.Errorf("the workspace helper sent an answer abox cannot read: %w", err)
	}
	if answer.Error != "" {
		return errors.New("the workspace helper refused: " + answer.Error)
	}
	if !answer.OK {
		return errors.New("the workspace helper did not release the slot")
	}
	return nil
}
