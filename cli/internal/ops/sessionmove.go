package ops

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// One working copy per repository: a lone repository's folder is work/OWNER__REPO, a member's is
// work/project.NAME/FOLDER only. The prepare moves a member's folder found at its old place, and a renamed project's
// folder, when no session of the person's is open; a move is a rename as the person, its git state kept (never a copy,
// never a git write). Work it cannot move, or finds twice, is said in one sentence each.

// SessionUnitsActive is the person's session units, which a move waits for (systemctl's pattern).
const SessionUnitsActive = "abox-dev-session-*"

// mover: the moves of one prepare, and their words.
type mover struct {
	rig  sessionRig
	res  *SessionPrepared
	verb string // the command to run again: a harness's word, or push
	unit string // the unit as the person named it
	open *bool  // a session is open (asked once, when something would move)
	cfg  *box.Config
	push bool // abox push's moves: a member's other copy is named at every push, not only at a clone anew
	// dry: the moves are planned, not made (abox push asks the repo host first from where the work is now); planned
	// holds each one, from and to
	dry     bool
	planned [][2]string
}

func newMover(rig sessionRig, res *SessionPrepared, verb, unit string, cfg *box.Config) *mover {
	if verb = strings.TrimSpace(verb); verb == "" {
		verb = "session open"
	}
	return &mover{rig: rig, res: res, verb: verb, unit: strings.TrimSpace(unit), cfg: cfg}
}

// now: where dir's work is before the planned moves (a planned move to it or to a folder above it), else dir.
func (m *mover) now(dir string) string {
	for _, mv := range m.planned {
		if mv[1] == dir {
			return mv[0]
		}
	}
	for _, mv := range m.planned {
		if rest, ok := strings.CutPrefix(dir, mv[1]+"/"); ok {
			return mv[0] + "/" + rest
		}
	}
	return dir
}

// tilde: a path under the work folder as the person writes it, ~/work/….
func (m *mover) tilde(path string) string {
	if rel, ok := strings.CutPrefix(path, m.rig.Work+"/"); ok {
		return "~/work/" + rel
	}
	return path
}

func (m *mover) stillThere(what, old string) {
	m.res.Notes = append(m.res.Notes, fmt.Sprintf("Your work in %s is still in %s, because a session is open there. "+
		"Close it, then run abox %s %s again.", what, m.tilde(old), m.verb, m.unit))
}

func (m *mover) earlier(what, old string) {
	m.res.Notes = append(m.res.Notes, fmt.Sprintf("Your earlier work in %s is in %s.", what, m.tilde(old)))
}

// sessionOpen: whether a person's session unit is active (asked once).
func (m *mover) sessionOpen(ctx context.Context) (bool, error) {
	if m.open == nil {
		if m.rig.Active == nil {
			return true, &Error{Kind: KindFailed, Detail: "cannot tell whether a session is open, so nothing moves"}
		}
		open, err := m.rig.Active(ctx)
		if err != nil {
			return true, &Error{Kind: KindFailed, Detail: "cannot tell whether a session is open: " + err.Error(), Err: err}
		}
		m.open = &open
	}
	return *m.open, nil
}

// move renames old to dir as the person when no session is open: false (and the sentence) when one is.
func (m *mover) move(ctx context.Context, what, old, dir string) (bool, error) {
	if m.dry {
		m.planned = append(m.planned, [2]string{old, dir})
		return true, nil
	}
	open, err := m.sessionOpen(ctx)
	if err != nil {
		return false, err
	}
	if open {
		m.stillThere(what, old)
		return false, nil
	}
	if _, errOut, err := m.rig.Run(ctx, m.rig.Work, nil, "sh", "-c",
		`if [ -e "$2" ]; then echo "$2 exists" >&2; exit 1; fi; exec mv -- "$1" "$2"`, "sh", old, dir); err != nil {
		return false, &Error{Kind: KindFailed, Detail: "cannot move " + old + " to " + dir + ": " + lastLine(errOut, err), Err: err}
	}
	m.res.Moved = append(m.res.Moved, "moved "+m.tilde(old)+" to "+m.tilde(dir))
	return true, nil
}

// renamed moves project.OLD to the project's folder when the renames file leads from OLD to the project's name and
// its folder is missing: false when a session kept it (the session then opens in the old folder). An OLD that is a
// configured project again is never followed (the runner's renamedTo): its folder is that project's.
func (m *mover) renamed(ctx context.Context, d Deps, cfg *box.Config, u box.SessionUnit, root string) (bool, error) {
	for _, old := range renamedFrom(readRenames(d), u.Name) {
		if _, configured := cfg.ProjectNamed(old); configured {
			continue
		}
		dir := m.rig.Work + "/" + box.ProjectFolder(old)
		if dir == root {
			continue
		}
		if st, err := m.rig.state(ctx, dir); err != nil || st == "" {
			continue
		}
		if st, err := m.rig.state(ctx, root); err != nil {
			return false, err
		} else if st != "" {
			m.earlier(u.Name, dir)
			return true, nil
		}
		moved, err := m.move(ctx, u.Name, dir, root)
		if !moved && err == nil {
			m.res.Folder, m.res.Start = dir, dir
		}
		return moved, err
	}
	return true, nil
}

// memberMoved: a member whose folder is missing gets its old place's clone (work/OWNER__REPO, its origin the
// gateway's), else its one clone in a project's folder no configured member holds (otherCopyMoved); kept is true when
// that work stays at the old place, so the member is not cloned anew this time. A member whose folder is there has its
// old place's clone reported.
func (m *mover) memberMoved(ctx context.Context, mem box.Member, dir string) (kept bool, err error) {
	slug := mem.Repo.Slug
	old := m.rig.Work + "/" + box.LongFolder(slug)
	if old == dir {
		return false, nil
	}
	ours, err := m.rig.gatewayClone(ctx, old, slug)
	if err != nil {
		return false, err
	}
	st, err := m.rig.state(ctx, dir)
	if err != nil {
		return false, err
	}
	if !ours {
		return m.otherCopyMoved(ctx, slug, dir, st)
	}
	if st != "" {
		m.earlier(slug, old)
		return false, nil
	}
	moved, err := m.move(ctx, slug, old, dir)
	return !moved, err
}

// otherCopyMoved (one working copy): a member whose folder is missing gets its one clone left in a
// project's folder that no configured member holds (a member moved from another project, or its folder renamed),
// under the same open-session rule. With several such clones none moves (the clone anew reports them); a clone a
// configured member holds is that member's working copy and stays. abox push names such a clone when the member's
// folder is there too, as the prepare does once at a clone anew.
func (m *mover) otherCopyMoved(ctx context.Context, slug, dir, st string) (kept bool, err error) {
	if st != "" && !m.push {
		return false, nil
	}
	copies := m.otherCopies(ctx, slug, dir)
	if st != "" {
		for _, c := range copies {
			m.earlier(slug, c)
		}
		return false, nil
	}
	if len(copies) != 1 {
		return false, nil
	}
	if !m.dry {
		if _, err := m.rig.mkdir(ctx, path.Dir(dir)); err != nil {
			return false, err
		}
	}
	moved, err := m.move(ctx, slug, copies[0], dir)
	return !moved, err
}

// otherCopies: slug's gateway clones in a project's folder (FOLDER the repository's name or OWNER__REPO) other than dir
// and no configured member's folder.
func (m *mover) otherCopies(ctx context.Context, slug, dir string) []string {
	held := map[string]bool{}
	if m.cfg != nil {
		for _, p := range m.cfg.Projects {
			if u, ok := m.cfg.SessionUnitOf(p.Name); ok && u.Project {
				for _, mem := range u.Members {
					held[memberDir(m.rig.Work+"/"+u.Folder, mem)] = true
				}
			}
		}
	}
	var out []string
	for _, found := range m.projectClones(ctx, slug) {
		if found == dir || held[found] || slices.Contains(out, found) {
			continue
		}
		if ours, err := m.rig.gatewayClone(ctx, found, slug); err == nil && ours {
			out = append(out, found)
		}
	}
	return out
}

// projectClones: the clones in a project's folder named for slug (a scan that fails finds none).
func (m *mover) projectClones(ctx context.Context, slug string) []string {
	short := slug[strings.Index(slug, "/")+1:]
	out, _, err := m.rig.Run(ctx, m.rig.Work, nil, "sh", "-c",
		`for d in "$1"/project.*/"$2" "$1"/project.*/"$3"; do if [ -e "$d/.git" ]; then echo "$d"; fi; done`,
		"sh", m.rig.Work, short, box.LongFolder(slug))
	if err != nil {
		return nil
	}
	var found []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			found = append(found, l)
		}
	}
	return found
}

// earlierWork reports a clone of slug left in a project's folder (a removed member's), once: when dir is cloned anew.
func (m *mover) earlierWork(ctx context.Context, slug, dir string) error {
	var said []string
	for _, found := range m.projectClones(ctx, slug) {
		if found == dir || slices.Contains(said, found) {
			continue
		}
		if ours, err := m.rig.gatewayClone(ctx, found, slug); err == nil && ours {
			said = append(said, found)
			m.earlier(slug, found)
		}
	}
	return nil
}

// state: "clone" (a .git is there), "folder" (something else is), "" (nothing is).
func (r sessionRig) state(ctx context.Context, dir string) (string, error) {
	state, _, err := r.Run(ctx, r.Work, nil, "sh", "-c", `if [ -e "$1/.git" ]; then echo clone; elif [ -e "$1" ]; then echo folder; fi`, "sh", dir)
	if err != nil {
		return "", &Error{Kind: KindFailed, Detail: "cannot look at " + dir, Err: err}
	}
	return strings.TrimSpace(state), nil
}

// gatewayClone: dir is a clone whose origin is the gateway's URL for slug (git remote get-url only reads).
func (r sessionRig) gatewayClone(ctx context.Context, dir, slug string) (bool, error) {
	st, err := r.state(ctx, dir)
	if err != nil || st != "clone" {
		return false, err
	}
	origin, _, err := r.Run(ctx, dir, nil, "git", "remote", "get-url", "origin")
	return err == nil && strings.TrimSpace(origin) == r.Remote(slug), nil
}

// readRenames: the renames file's lines, in order (none when it is missing or does not parse).
func readRenames(d Deps) []ProjectRename {
	renames, err := box.ReadProjectRenames(d.S.FS.ReadFile, d.P)
	if err != nil {
		d.warn("no renamed project's folder moves: %v", err)
	}
	return renames
}

// renamedFrom: each earlier name whose renames lead to name, the newest rename first.
func renamedFrom(renames []ProjectRename, name string) []string {
	var out []string
	for i := len(renames) - 1; i >= 0; i-- {
		from := renames[i].From
		cur := from
		for _, r := range renames[i:] {
			if strings.EqualFold(r.From, cur) {
				cur = r.To
			}
		}
		if from != "" && strings.EqualFold(cur, name) && !strings.EqualFold(from, name) &&
			!slices.ContainsFunc(out, func(s string) bool { return strings.EqualFold(s, from) }) {
			out = append(out, from)
		}
	}
	return out
}

// boxSessionOpen asks systemd, as root, whether a person's session unit is active.
func boxSessionOpen(d Deps) func(ctx context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		res, err := d.S.Runner.Run(ctx, sys.Cmd{Name: "systemctl", Args: []string{"list-units", "--plain", "--no-legend",
			"--state=active", SessionUnitsActive}, Timeout: sys.TimeoutQuick})
		if err != nil {
			return true, err
		}
		if !res.OK() {
			return true, fmt.Errorf("systemctl exited with status %d", res.ExitCode)
		}
		return strings.TrimSpace(string(res.Stdout)) != "", nil
	}
}
