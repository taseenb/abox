package ops

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
)

// SessionPushArgs: the unit, the title of what is uncommitted (and of a branch made from the default one), and
// whether a draft is opened per pushed member.
type SessionPushArgs struct {
	Unit  string `json:"unit"`
	Title string `json:"title,omitempty"`
	PR    bool   `json:"pr,omitempty"`
}

// SessionPushed: each member's push (no review, no tests). Moved names each folder moved to its one place
// first, Notes the earlier work found at another place, as the prepare says them.
type SessionPushed struct {
	Unit    string         `json:"unit"`
	Members []MemberPushed `json:"members"`
	Moved   []string       `json:"moved,omitempty"`
	Notes   []string       `json:"notes,omitempty"`
}

// MemberPushed: Result is "pushed", "nothing to push", "not prepared" or "refused"; Lines are git's remote: and
// rejection lines (and DraftNotOpened's line when pr's draft failed); Link is the draft's with pr, else the host's own
// link when it gave one. Draft is "draft opened" or "already open" with pr; Committed the files committed now.
type MemberPushed struct {
	Repo      string   `json:"repo"`
	Path      string   `json:"path"`
	Branch    string   `json:"branch,omitempty"`
	Result    string   `json:"result"`
	Link      string   `json:"link,omitempty"`
	Draft     string   `json:"draft,omitempty"`
	Committed int      `json:"committed,omitempty"`
	Lines     []string `json:"lines,omitempty"`
}

const (
	PushedResult   = "pushed"
	NothingToPush  = "nothing to push"
	NotPrepared    = "not prepared"
	RefusedResult  = "refused"
	DraftOpened    = "draft opened"
	AlreadyOpen    = "already open"
	TitleNeeded    = "title"
	DraftNotOpened = "the draft was not opened: "
	titleSlugLimit = 50
)

// memberWork is what a member folder holds before the push; subject is the draft's title once pushed.
type memberWork struct {
	dir, repo, branch, def, subject string
	dirty, work, pushed             bool
}

// draftable: with pr, a branch on origin that is not the default gets its draft even with nothing new.
func (w *memberWork) draftable() bool { return w.pushed && !strings.EqualFold(w.branch, w.def) }

func sessionPush(ctx context.Context, d Deps, a SessionPushArgs) (*SessionPushed, error) {
	title, err := pushTitle(a.Title)
	if err != nil {
		return nil, err
	}
	unit, err := pushUnit(d, a.Unit)
	if err != nil {
		return nil, err
	}
	cfg, u, err := sessionUnit(d, unit)
	if err != nil {
		return nil, err
	}
	if u.Start != "" {
		// a member named: that member only, in its project's folder
		u.Members = slices.DeleteFunc(slices.Clone(u.Members), func(m box.Member) bool { return m.Folder != u.Start })
	}
	rig, err := sessionRigOf(ctx, d)
	if err != nil {
		return nil, err
	}
	if err := pushAsksFirst(ctx, d, rig, cfg, u, unit, a.PR); err != nil {
		return nil, err
	}
	moves, err := pushMoves(ctx, d, rig, cfg, u, unit)
	if err != nil {
		return nil, err
	}
	res, err := rig.push(ctx, u, title, a.PR)
	if res != nil {
		res.Moved, res.Notes = moves.Moved, moves.Notes
	}
	return res, err
}

// pushMoves moves the unit's folders to their one place before any work is read, as the prepare does (no clone): a
// renamed project's folder, then each member's old folder. Work a session keeps at its old place refuses the push,
// in the prepare's words, and nothing is pushed.
func pushMoves(ctx context.Context, d Deps, rig sessionRig, cfg *box.Config, u box.SessionUnit, unit string) (*SessionPrepared, error) {
	res := &SessionPrepared{}
	mv := newMover(rig, res, "push", unit, cfg)
	mv.push = true
	return res, moveUnit(ctx, d, mv, cfg, u)
}

// pushAsksFirst: a push that would move a folder asks the repo host first, from where each member's work is now, so a
// refused push moves nothing (the moves wait for it as the commits do).
func pushAsksFirst(ctx context.Context, d Deps, rig sessionRig, cfg *box.Config, u box.SessionUnit, unit string, pr bool) error {
	mv := newMover(rig, &SessionPrepared{}, "push", unit, cfg)
	mv.push, mv.dry = true, true
	if err := moveUnit(ctx, d, mv, cfg, u); err != nil || len(mv.planned) == 0 {
		return err
	}
	root := rig.Work + "/" + u.Folder
	var works []*memberWork
	for _, m := range u.Members {
		w, err := rig.workOf(ctx, mv.now(memberDir(root, m)), m.Repo)
		if err != nil {
			return err
		}
		works = append(works, w)
	}
	return rig.preflight(ctx, works, pr)
}

// moveUnit makes (or, dry, plans) the unit's moves with mv; a session that keeps work refuses, in mv's words.
func moveUnit(ctx context.Context, d Deps, mv *mover, cfg *box.Config, u box.SessionUnit) error {
	rig, res := mv.rig, mv.res
	root := rig.Work + "/" + u.Folder
	if u.Project {
		goOn, err := mv.renamed(ctx, d, cfg, u, root)
		if err != nil {
			return err
		}
		if !goOn {
			return Refused("%s", strings.Join(res.Notes, " "))
		}
		for _, m := range u.Members { // a member's old folder moves into the project's: make it first
			if st, err := rig.state(ctx, rig.Work+"/"+box.LongFolder(m.Repo.Slug)); err == nil && st == "clone" && !mv.dry {
				if _, err := rig.mkdir(ctx, root); err != nil {
					return err
				}
				break
			}
		}
	}
	for _, m := range u.Members {
		kept, err := mv.memberMoved(ctx, m, memberDir(root, m))
		if err != nil {
			return err
		}
		if kept {
			return Refused("%s", strings.Join(res.Notes, " "))
		}
	}
	return nil
}

func pushTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if strings.ContainsAny(title, "\n\r\x00") {
		return "", BadRequest("a title is one line")
	}
	return title, nil
}

// push reads every member, asks their access (nothing changes when one is refused), then commits and pushes each one
// with work, and with pr opens the drafts.
func (r sessionRig) push(ctx context.Context, u box.SessionUnit, title string, pr bool) (*SessionPushed, error) {
	root := r.Work + "/" + u.Folder
	res := &SessionPushed{Unit: u.Name, Members: []MemberPushed{}}
	var works []*memberWork
	var dirty []string
	for _, m := range u.Members {
		w, err := r.workOf(ctx, memberDir(root, m), m.Repo)
		if err != nil {
			return nil, err
		}
		works = append(works, w)
		if w != nil && w.dirty {
			dirty = append(dirty, w.dir)
		}
	}
	if len(dirty) > 0 && title == "" {
		named := u.Name
		if u.Start != "" && len(u.Members) == 1 { // a member pushed alone is named again
			named = u.Members[0].Repo.Slug
		}
		return nil, &Error{Kind: KindRefused, Hint: TitleNeeded,
			Detail: "a title is needed for the work not committed in " + strings.Join(dirty, ", ") + ". Run abox push " + named + " -m TITLE to push"}
	}
	if err := r.preflight(ctx, works, pr); err != nil {
		return nil, err
	}
	for i, w := range works {
		m := u.Members[i]
		if w == nil {
			res.Members = append(res.Members, MemberPushed{Repo: m.Repo.Slug, Path: memberDir(root, m), Result: NotPrepared})
			continue
		}
		res.Members = append(res.Members, r.pushMember(ctx, w, title))
	}
	if pr {
		r.drafts(ctx, res, works)
	}
	return res, nil
}

// pushUnit is the unit named, else the only one configured (a project's member is its project's); none named among
// several is a bad request naming them.
func pushUnit(d Deps, name string) (string, error) {
	if name = strings.TrimSpace(name); name != "" {
		return name, nil
	}
	cfg, ok := apply.ConfigAt(d.S.FS, d.P.ConfigDeployed)
	if !ok {
		return "", Refused("the box has no deployed configuration. Run sudo abox config sync to deploy it")
	}
	units := cfg.UnitRows()
	switch len(units) {
	case 0:
		return "", Refused("the box has no repository and no project. Run abox repos add OWNER/REPO to add one")
	case 1:
		return units[0].Name, nil
	}
	return "", BadRequest("%s", box.NeedsAUnit("push", box.UnitNames(units)))
}

// workOf reads a member folder: nil when it is not a clone.
func (r sessionRig) workOf(ctx context.Context, dir string, repo box.Repo) (*memberWork, error) {
	if _, _, err := r.Run(ctx, dir, nil, "git", "rev-parse", "--git-dir"); err != nil {
		return nil, nil
	}
	w := &memberWork{dir: dir, repo: repo.Slug}
	git := func(args ...string) (string, error) {
		out, _, err := r.Run(ctx, dir, nil, append([]string{"git"}, args...)...)
		return strings.TrimSpace(out), err
	}
	status, err := git("status", "--porcelain")
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: "cannot read the git status of " + dir, Err: err}
	}
	w.dirty = status != ""
	if w.branch, err = git("symbolic-ref", "--short", "-q", "HEAD"); err != nil || w.branch == "" {
		return nil, Refused("%s is on no branch (a detached HEAD). Run git switch -c BRANCH there to name its work", dir)
	}
	w.def = repo.Base
	if head, err := git("symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"); err == nil && strings.HasPrefix(head, "origin/") {
		w.def = strings.TrimPrefix(head, "origin/")
	}
	if _, err := git("rev-parse", "-q", "--verify", "refs/remotes/origin/"+w.branch); err != nil {
		w.work = true // a branch origin has not
	} else if n, err := git("rev-list", "--count", "refs/remotes/origin/"+w.branch+"..HEAD"); err != nil || n != "0" {
		w.work, w.pushed = true, true
	} else {
		w.pushed = true
	}
	w.work = w.work || w.dirty
	return w, nil
}

// pushMember commits what is uncommitted, moves work off the default branch to abox/<slug>, and pushes HEAD.
func (r sessionRig) pushMember(ctx context.Context, w *memberWork, title string) MemberPushed {
	out := MemberPushed{Repo: w.repo, Path: w.dir, Branch: w.branch}
	git := func(args ...string) (string, string, error) {
		o, e, err := r.Run(ctx, w.dir, nil, append([]string{"git"}, args...)...)
		return strings.TrimSpace(o), e, err
	}
	if !w.work {
		out.Result = NothingToPush
		w.subject, _, _ = git("log", "-1", "--format=%s")
		return out
	}
	fail := func(what, errOut string, err error) MemberPushed {
		out.Result = RefusedResult
		if strings.Contains(errOut, "index.lock") {
			out.Lines = append(out.Lines, "Another git command is running in "+w.dir+".")
			return out
		}
		out.Lines = append(out.Lines, what+": "+lastLine(errOut, err))
		return out
	}
	if w.dirty {
		if _, e, err := git("add", "-A"); err != nil {
			return fail("git add", e, err)
		}
		if _, e, err := git("commit", "-q", "-m", title); err != nil {
			return fail("git commit", e, err)
		}
		if files, _, err := git("show", "--name-only", "--format=", "HEAD"); err == nil && files != "" {
			out.Committed = len(strings.Split(files, "\n"))
		}
	}
	w.subject = title
	if w.subject == "" {
		w.subject, _, _ = git("log", "-1", "--format=%s")
	}
	if strings.EqualFold(w.branch, w.def) {
		branch := r.freeBranch(ctx, w.dir, "abox/"+TitleSlug(w.subject))
		if _, e, err := git("switch", "-q", "-c", branch); err != nil {
			return fail("git switch", e, err)
		}
		if _, _, err := git("rev-parse", "-q", "--verify", "refs/remotes/origin/"+w.def); err == nil {
			if _, e, err := git("branch", "-f", w.branch, "refs/remotes/origin/"+w.def); err != nil {
				return fail("git branch", e, err)
			}
		}
		out.Branch = branch
	}
	_, e, err := git("push", "-u", "origin", "HEAD")
	out.Lines = append(out.Lines, pushLines(e)...)
	if err != nil {
		if strings.Contains(e, "index.lock") {
			return fail("git push", e, err)
		}
		out.Result = RefusedResult
		if moved(out.Lines) {
			out.Lines = append(out.Lines, "The branch moved on "+r.title()+". Run git pull --rebase in the folder, then abox push again.")
		}
		if len(out.Lines) == 0 {
			out.Lines = []string{lastLine(e, err)}
		}
		return out
	}
	out.Result = PushedResult
	out.Link = hostLink(out.Lines)
	return out
}

// drafts opens a draft per member pushed, and per pushed branch with nothing new (or names the one already open).
func (r sessionRig) drafts(ctx context.Context, res *SessionPushed, works []*memberWork) {
	var due []int
	var slugs []string
	branches := map[string]bool{}
	for i, m := range res.Members {
		if w := works[i]; m.Result == PushedResult || m.Result == NothingToPush && w != nil && w.draftable() {
			due = append(due, i)
			slugs = append(slugs, m.Repo)
			branches[m.Branch] = true
		}
	}
	body := "Pushed from an abox session."
	if len(slugs) > 1 {
		body += " Part of one change across " + strings.Join(slugs, ", ")
		if len(branches) == 1 {
			body += " (branch " + res.Members[due[0]].Branch + ")"
		}
		body += "."
	}
	for _, i := range due {
		m := &res.Members[i]
		url, existing, err := r.Draft(ctx, m.Repo, m.Branch, works[i].subject, body)
		switch {
		case err != nil:
			m.Lines = append(m.Lines, DraftNotOpened+err.Error())
		case existing:
			m.Link, m.Draft = url, AlreadyOpen
		default:
			m.Link, m.Draft = url, DraftOpened
		}
	}
}

// moved: git refused the push as not a fast-forward (the remote's branch has commits this one lacks).
func moved(lines []string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, "! ") && (strings.Contains(l, "(fetch first)") || strings.Contains(l, "(non-fast-forward)")) {
			return true
		}
	}
	return false
}

func (r sessionRig) title() string {
	if r.Title == nil {
		return "the repo host"
	}
	return r.Title()
}

// freeBranch is name, else name-2, name-3… when a local branch has it.
func (r sessionRig) freeBranch(ctx context.Context, dir, name string) string {
	for i := 1; i < 100; i++ {
		try := name
		if i > 1 {
			try = name + "-" + strconv.Itoa(i)
		}
		if _, _, err := r.Run(ctx, dir, nil, "git", "rev-parse", "-q", "--verify", "refs/heads/"+try); err != nil {
			return try
		}
	}
	return fmt.Sprintf("%s-%d", name, 100)
}

// pushLines keeps git's remote: lines and its rejections (! [rejected], ! [remote rejected]).
func pushLines(stderr string) []string {
	var out []string
	for _, l := range strings.Split(stderr, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "remote:") && strings.TrimSpace(strings.TrimPrefix(t, "remote:")) != "" || strings.HasPrefix(t, "! ") {
			out = append(out, t)
		}
	}
	return out
}

// hostLink is the first web link in the host's remote: lines (its "create a pull request" link).
func hostLink(lines []string) string {
	for _, l := range lines {
		if !strings.HasPrefix(l, "remote:") {
			continue
		}
		for _, f := range strings.Fields(l) {
			if strings.HasPrefix(f, "https://") || strings.HasPrefix(f, "http://") {
				return f
			}
		}
	}
	return ""
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// TitleSlug is a title as a branch's last part: lower case, [a-z0-9-], 50 characters at most, never empty ("update").
func TitleSlug(title string) string {
	s := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > titleSlugLimit {
		s = strings.TrimRight(s[:titleSlugLimit], "-")
	}
	if s == "" {
		return "update"
	}
	return s
}
