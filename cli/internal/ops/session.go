package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The person's session folders and their push: root asks, the work is done as the person's account
// in ~abox-dev/work, each clone's origin the gateway with git's store helper (the secret is only in its file).

const sessionTimeout = 10 * time.Minute

func init() {
	register(
		&Op{Name: "session.prepare", Write: true, Root: true, NoPage: true, CLIOnly: true, Timeout: sessionTimeout,
			Decode: strict[SessionPrepareArgs], Run: typed(sessionPrepare), AuditArgs: sessionAudit},
		&Op{Name: "session.push", Write: true, Root: true, Sensitive: true, NoPage: true, CLIOnly: true, Timeout: sessionTimeout,
			Decode: strict[SessionPushArgs], Run: typed(sessionPush), AuditArgs: sessionAudit},
	)
}

type SessionPrepareArgs struct {
	Unit string `json:"unit"`
	// Verb: the command the person ran (a harness's word, or push), which a note asks them to run again.
	Verb string `json:"verb,omitempty"`
}

// SessionPrepared: the unit's folder and each folder in it, made now or found as it was. Start is the folder the
// harness starts in (a named member's, else Folder). Moved names each folder moved to its one place now; Notes are
// the work left where it was, one sentence each, which the CLI prints as warnings.
type SessionPrepared struct {
	Unit    string          `json:"unit"`
	Folder  string          `json:"folder"`
	Start   string          `json:"start"`
	Folders []SessionFolder `json:"folders"`
	Moved   []string        `json:"moved,omitempty"`
	Notes   []string        `json:"notes,omitempty"`
}

type SessionFolder struct {
	Path string `json:"path"`
	Repo string `json:"repo,omitempty"`
	Made bool   `json:"made"`
	Note string `json:"note,omitempty"`
}

// sessionRig is how the session operations reach the person's account and the gateway; a test's stands in.
type sessionRig struct {
	Work string
	// Remote is a repository's clone URL through the gateway.
	Remote func(slug string) string
	// Run runs args as the person's account in dir, stdin given to it.
	Run func(ctx context.Context, dir string, stdin []byte, args ...string) (stdout, stderr string, err error)
	// Draft opens a draft change through the gateway's draft endpoint, as the person's account: its URL, and whether
	// it was already open.
	Draft func(ctx context.Context, slug, head, title, body string) (string, bool, error)
	// Access is why the box cannot push to slug (and, with change, open changes there): "" when it can (nil: unasked);
	// answered is false when the read itself failed (why then says so).
	Access func(ctx context.Context, slug string, change bool) (why string, answered bool)
	// Title is the repo host's name, for the push's own words.
	Title func() string
	// Active: a session of the person's is open (an abox-dev-session-* unit is active), which a folder's move waits for.
	Active func(ctx context.Context) (bool, error)
	// WriteHome writes a file (a path relative to the person's home) as the person (session.prefs).
	WriteHome func(rel string, data []byte) error
	// Wait shows words while a clone runs (Deps.Wait; nil says nothing).
	Wait func(words string) (done func())
	// Lock holds folder (a unit's folder name) for one prepare: held false when another open holds it (nil: no lock).
	Lock func(folder string) (release func(), held bool, err error)
}

var sessionRigOf = boxSessionRig

// boxSessionRig runs as the account recorded in the instance (runuser, env -i: its HOME, USER, PATH and the
// extensions' env, GIT_TERMINAL_PROMPT=0).
func boxSessionRig(ctx context.Context, d Deps) (sessionRig, error) {
	data, err := d.S.FS.ReadFile(d.P.Instance)
	if err != nil {
		return sessionRig{}, Refused("the box has no person's account yet. Run sudo abox upgrade to make it")
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return sessionRig{}, &Error{Kind: KindFailed, Detail: fmt.Sprintf("cannot read %s: %v", d.P.Instance, err), Err: err}
	}
	rec := in.DevAccount
	if rec.Name == "" || rec.Home == "" {
		return sessionRig{}, Refused("the box has no person's account yet. Run sudo abox upgrade to make it")
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return sessionRig{}, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	dev := box.DevAccountRecorded(in, d.P, nil, nil)
	env := append(ext.DevEnviron(state, dev, d.P.Tree), "GIT_TERMINAL_PROMPT=0")
	run := func(ctx context.Context, dir string, stdin []byte, args ...string) (string, string, error) {
		argv := append([]string{"-u", dev.User, "--", "env", "-i"}, env...)
		argv = append(argv, "sh", "-c", `cd "$1" || exit 1; shift; exec "$@"`, "sh", dir)
		var out, errOut bytes.Buffer
		// a new session: no git hook or fsmonitor of the person's gets the caller's terminal, and the timeout ends the group
		c := sys.Cmd{Name: "runuser", Args: append(argv, args...), Stdout: &out, Stderr: &errOut, Timeout: sessionTimeout,
			NewSession: true}
		if stdin != nil {
			c.Stdin = bytes.NewReader(stdin)
		}
		res, err := d.S.Runner.Run(ctx, c)
		if err == nil && !res.OK() {
			// the runner's error is only a command that could not run: an exit status is a failure here too
			err = fmt.Errorf("%s exited with status %d%s", args[0], res.ExitCode, signalNote(res.Signal))
		}
		return out.String(), errOut.String(), err
	}
	rig := sessionRig{Work: dev.Work(), Remote: box.GatewayURL, Run: run, Access: boxAccess(d), Title: boxTitle(d), Active: boxSessionOpen(d),
		WriteHome: homeWriter(ctx, d, dev), Lock: folderLock(d)}
	rig.Draft = func(ctx context.Context, slug, head, title, body string) (string, bool, error) {
		out, errOut, err := run(ctx, dev.Work(), []byte(body), filepath.Join(d.P.Bin, "abox"), "gateway", "draft",
			"--slug", slug, "--head", head, "--title", title)
		if err != nil {
			return "", false, errors.New(lastLine(errOut, err))
		}
		url, existing, _ := strings.Cut(strings.TrimSpace(out), "\n")
		return strings.TrimSpace(url), strings.TrimSpace(existing) == "existing", nil
	}
	return rig, nil
}

// sessionUnit is the deployed configuration's unit name, else a refusal naming them.
func sessionUnit(d Deps, name string) (*box.Config, box.SessionUnit, error) {
	cfg, ok := apply.ConfigAt(d.S.FS, d.P.ConfigDeployed)
	if !ok {
		return nil, box.SessionUnit{}, Refused("the box has no deployed configuration. Run sudo abox config sync to deploy it")
	}
	u, ok := cfg.SessionUnitOf(strings.TrimSpace(name))
	if !ok {
		return nil, box.SessionUnit{}, Refused("%s is neither a configured repository nor a project. Run abox repos list to see them",
			quoteUnit(name))
	}
	return cfg, u, nil
}

func quoteUnit(name string) string {
	if name == "" {
		return "an empty name"
	}
	return fmt.Sprintf("%q", name)
}

func sessionPrepare(ctx context.Context, d Deps, a SessionPrepareArgs) (*SessionPrepared, error) {
	return PrepareSession(ctx, d, a)
}

// ErrNoIdentity: a folder still to clone, and the person's global git config holds no name or email (session.prefs
// sets them).
var ErrNoIdentity = errors.New("the person's git identity is not set")

// PrepareSession is session.prepare's work for a caller already root (abox session open). The git identity is the
// person's global git config (session.prefs sets it); without it only a folder still to clone is refused.
func PrepareSession(ctx context.Context, d Deps, a SessionPrepareArgs) (*SessionPrepared, error) {
	cfg, u, err := sessionUnit(d, a.Unit)
	if err != nil {
		return nil, err
	}
	rig, err := sessionRigOf(ctx, d)
	if err != nil {
		return nil, err
	}
	rig.Wait = d.Wait
	root := rig.Work + "/" + u.Folder
	res := &SessionPrepared{Unit: u.Name, Folder: root, Start: root, Folders: []SessionFolder{}}
	mv := newMover(rig, res, a.Verb, a.Unit, cfg)
	if rig.Lock != nil {
		release, held, err := rig.Lock(u.Folder)
		if err != nil {
			return nil, &Error{Kind: KindFailed, Detail: "cannot lock " + u.Folder + ": " + err.Error(), Err: err}
		}
		if !held {
			return nil, Refused("Another abox %s is cloning %s. Wait for it, then run abox %s %s again", mv.verb, u.Name, mv.verb, mv.unit)
		}
		defer release()
	}
	if u.Project {
		if goOn, err := mv.renamed(ctx, d, cfg, u, root); err != nil || !goOn {
			return res, err
		}
		for _, dir := range []string{root, root + "/" + box.SessionScratch} {
			made, err := rig.mkdir(ctx, dir)
			if err != nil {
				return nil, err
			}
			res.Folders = append(res.Folders, SessionFolder{Path: dir, Made: made})
		}
	}
	// the moves come before any clone
	kept := map[string]bool{}
	for _, m := range u.Members {
		k, err := mv.memberMoved(ctx, m, memberDir(root, m))
		if err != nil {
			return nil, err
		}
		kept[m.Repo.Slug] = k
	}
	for _, m := range u.Members {
		if kept[m.Repo.Slug] {
			continue
		}
		dir := memberDir(root, m)
		f, err := rig.cloneOnce(ctx, dir, m.Repo.Slug)
		if err != nil {
			return nil, err
		}
		if f.Made {
			_ = mv.earlierWork(ctx, m.Repo.Slug, dir)
			res.Notes = append(res.Notes, rig.firstCloneAccess(ctx, m.Repo.Slug)...)
		}
		res.Folders = append(res.Folders, f)
		if u.Start != "" && m.Folder == u.Start {
			res.Start = dir
		}
	}
	return res, nil
}

// firstCloneAccess: at a repository's first clone, the push's preflight line when the box cannot push there (a
// warning, the session opens); nothing when it can or the read failed (the push asks again).
func (r sessionRig) firstCloneAccess(ctx context.Context, slug string) []string {
	if r.Access == nil {
		return nil
	}
	if why, answered := r.Access(ctx, slug, false); answered && why != "" {
		return []string{slug + ": " + why}
	}
	return nil
}

func memberDir(root string, m box.Member) string {
	if m.Folder == "" {
		return root
	}
	return root + "/" + m.Folder
}

// mkdir makes dir 0750 as the person, or finds it.
func (r sessionRig) mkdir(ctx context.Context, dir string) (bool, error) {
	out, errOut, err := r.Run(ctx, r.Work, nil, "sh", "-c", `if [ -d "$1" ]; then echo found; else mkdir -m 0750 "$1" && echo made; fi`, "sh", dir)
	if err != nil {
		return false, &Error{Kind: KindFailed, Detail: "cannot make " + dir + ": " + lastLine(errOut, err), Err: err}
	}
	return strings.TrimSpace(out) == "made", nil
}

// cloneOnce clones slug through the gateway into dir with the store helper (the identity is the person's global git
// config); a folder already there is left as it is (a clone whose origin is not the gateway's is reported).
func (r sessionRig) cloneOnce(ctx context.Context, dir, slug string) (SessionFolder, error) {
	f := SessionFolder{Path: dir, Repo: slug}
	state, err := r.state(ctx, dir)
	if err != nil {
		return f, err
	}
	switch state {
	case "clone":
		origin, _, err := r.Run(ctx, dir, nil, "git", "remote", "get-url", "origin")
		if err != nil || strings.TrimSpace(origin) != r.Remote(slug) {
			f.Note = "its origin is not the gateway's: left as it is"
		}
		return f, nil
	case "folder":
		f.Note = "not a git clone: left as it is"
		return f, nil
	}
	if !r.identity(ctx) {
		return f, &Error{Kind: KindRefused, Err: ErrNoIdentity, Detail: fmt.Sprintf("%s is not cloned yet, and its first open needs your git name and email. "+
			"Run abox from your own computer, where git config holds them", slug)}
	}
	if r.Wait != nil {
		defer r.Wait(fmt.Sprintf("Cloning %s through the gateway (first open)…", slug))()
	}
	// the clone reads the gateway's secret from the person's store too: the clone's own config sets the helper after
	if _, errOut, err := r.Run(ctx, filepath.Dir(dir), nil, "git", "-c", "credential.helper=store", "clone", "--quiet",
		r.Remote(slug), filepath.Base(dir)); err != nil {
		r.unclone(ctx, dir)
		return f, &Error{Kind: KindFailed, Detail: "cannot clone " + slug + " through the gateway" + gitReason(errOut, err), Err: err}
	}
	if _, errOut, err := r.Run(ctx, dir, nil, "git", "config", "credential.helper", "store"); err != nil {
		r.unclone(ctx, dir)
		return f, &Error{Kind: KindFailed, Detail: fmt.Sprintf("cannot set credential.helper in %s: %s", dir, lastLine(errOut, err)), Err: err}
	}
	f.Made = true
	return f, nil
}

// unclone removes a clone this prepare began and did not finish (Ctrl-C, a failure), so the next open clones again.
// It runs past a cancelled context: the runner's own timeout still bounds it.
func (r sessionRig) unclone(ctx context.Context, dir string) {
	if !strings.HasPrefix(dir, r.Work+"/") {
		return
	}
	_, _, _ = r.Run(context.WithoutCancel(ctx), r.Work, nil, "rm", "-rf", "--", dir)
}

// folderLock: a lock file per unit folder in the box's state folder (root's: the person cannot hold it), released
// when the prepare ends or its process does.
func folderLock(d Deps) func(folder string) (func(), bool, error) {
	return func(folder string) (func(), bool, error) {
		dir := filepath.Join(d.P.StateDir, "session-locks")
		if err := d.S.FS.EnsureDir(dir, 0o700); err != nil {
			return nil, false, err
		}
		lock, held, err := sys.TryLock(filepath.Join(dir, strings.ReplaceAll(folder, "/", "_")+".lock"))
		if err != nil || !held {
			return nil, held, err
		}
		return lock.Release, true, nil
	}
}

// signalNote names the signal that ended a command, if one did.
func signalNote(sig string) string {
	if sig == "" {
		return ""
	}
	return " (" + sig + ")"
}

// gitReason: the gateway's remote: lines, which name the reason and its fix, else git's last line (": LINE").
func gitReason(stderr string, err error) string {
	var said []string
	for _, l := range pushLines(stderr) {
		t := strings.TrimSpace(strings.TrimPrefix(l, "remote:"))
		if t = strings.TrimSpace(strings.TrimPrefix(t, "abox:")); t != l && t != "" && !slices.Contains(said, t) {
			said = append(said, t)
		}
	}
	if len(said) == 0 {
		return ": " + lastLine(stderr, err)
	}
	return ". " + strings.Join(said, " ")
}

// lastLine is a command's last line of output, else its error.
func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	if err != nil {
		return err.Error()
	}
	return "no output"
}

var unitWord = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// sessionAudit names a well-formed unit (a slug or a project's name), never a title, an identity or a path.
func sessionAudit(args any) map[string]any {
	out := map[string]any{}
	unit := ""
	switch a := args.(type) {
	case SessionPrepareArgs:
		unit = a.Unit
	case SessionPushArgs:
		unit, out["pr"] = a.Unit, a.PR
	}
	if box.ValidRepoSlug(unit) || unitWord.MatchString(unit) {
		out["unit"] = unit
	}
	return out
}
