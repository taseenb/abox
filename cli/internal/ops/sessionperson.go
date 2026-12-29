package ops

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// PersonPush is abox push run by the person's account itself, inside a session: git runs as the caller
// (no sudo, no runuser), the gateway's access and draft routes are asked in process, and the unit is the folder under
// Work that Dir is in (or the one named). Access and Draft ask the gateway (its access and draft routes).
type PersonPush struct {
	FS     sys.FS
	Runner sys.Runner
	Work   string
	Dir    string
	Access func(ctx context.Context, slug string, change bool) (sys.RepoAccess, error)
	Draft  func(ctx context.Context, slug, head, title, body string) (url string, existing bool, err error)
	Now    func() time.Time
}

// NotInWork is the refusal of a push run outside a session folder.
const NotInWork = "Run abox push in a repository's or a project's folder under ~/work"

// PushAsPerson pushes the unit as the person's account.
func PushAsPerson(ctx context.Context, p PersonPush, a SessionPushArgs) (*SessionPushed, error) {
	title, err := pushTitle(a.Title)
	if err != nil {
		return nil, err
	}
	rig := personRig(p)
	u, err := rig.unitHere(ctx, p.FS, p.Dir, a.Unit)
	if err != nil {
		return nil, err
	}
	return rig.push(ctx, u, title, a.PR)
}

func personRig(p PersonPush) sessionRig {
	run := func(ctx context.Context, dir string, stdin []byte, args ...string) (string, string, error) {
		var out, errOut bytes.Buffer
		c := sys.Cmd{Name: args[0], Args: args[1:], Dir: dir, Env: []string{"GIT_TERMINAL_PROMPT=0"}, Stdout: &out, Stderr: &errOut,
			Timeout: sessionTimeout, NewSession: true}
		if stdin != nil {
			c.Stdin = bytes.NewReader(stdin)
		}
		res, err := p.Runner.Run(ctx, c)
		if err == nil && !res.OK() {
			err = fmt.Errorf("%s exited with status %d%s", args[0], res.ExitCode, signalNote(res.Signal))
		}
		return out.String(), errOut.String(), err
	}
	return sessionRig{Work: p.Work, Remote: box.GatewayURL, Run: run,
		Draft: p.Draft,
		Access: func(ctx context.Context, slug string, change bool) (string, bool) {
			a, err := p.Access(ctx, slug, change)
			return accessReason("the repo host", slug, a, err, change, doctorFromHome, nowOf(p.Now)), err == nil
		},
		Title: func() string { return "the repo host" }}
}

// unitHere is the unit named (its folder under Work), else the one dir is in: ~/work/OWNER__REPO/… or
// ~/work/project.NAME/…; a project's members are its folders that are clones, each slug read from its origin. A
// member's slug, or dir in a member's folder, is that member only, in its project's folder.
func (r sessionRig) unitHere(ctx context.Context, fs sys.FS, dir, name string) (box.SessionUnit, error) {
	folder, member := "", ""
	switch name = strings.TrimSpace(name); {
	case strings.Contains(name, "/"):
		folder = box.LongFolder(name)
		if info, err := fs.Stat(r.Work + "/" + folder); err != nil || !info.IsDir() {
			if f, m := r.memberFolder(ctx, fs, name); f != "" {
				folder, member = f, m
			}
		}
	case name != "":
		folder = "project." + name
	default:
		rel, err := filepath.Rel(r.Work, filepath.Clean(dir))
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
			return box.SessionUnit{}, Refused("%s is not in a session folder. %s", dir, NotInWork)
		}
		parts := strings.SplitN(rel, "/", 3)
		folder = parts[0]
		if len(parts) > 1 && strings.HasPrefix(folder, "project.") {
			member = parts[1]
		}
	}
	root := r.Work + "/" + folder
	project, ok := strings.CutPrefix(folder, "project.")
	if !ok {
		owner, repo, ok := strings.Cut(folder, "__")
		if !ok || owner == "" || repo == "" {
			return box.SessionUnit{}, Refused("%s is not a repository's or a project's folder. %s", root, NotInWork)
		}
		slug := owner + "/" + repo
		return box.SessionUnit{Name: slug, Folder: folder, Members: []box.Member{{Repo: box.Repo{Slug: slug}}}}, nil
	}
	entries, err := fs.ReadDir(root)
	if err != nil {
		return box.SessionUnit{}, Refused("%s is not a session folder. %s", root, NotInWork)
	}
	u := box.SessionUnit{Name: project, Project: true, Folder: folder}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == box.SessionScratch {
			continue
		}
		url, _, err := r.Run(ctx, root+"/"+e.Name(), nil, "git", "remote", "get-url", "origin")
		if slug := slugOfURL(url); err == nil && slug != "" {
			u.Members = append(u.Members, box.Member{Repo: box.Repo{Slug: slug}, Folder: e.Name()})
		}
	}
	// a member's folder: that member only (another folder in the project's is the project)
	for _, m := range u.Members {
		if m.Folder == member {
			u.Start, u.Members = member, []box.Member{m}
			break
		}
	}
	return u, nil
}

// memberFolder finds slug's clone in a project's folder (project.NAME/FOLDER, FOLDER its short name or OWNER__REPO,
// its origin's slug slug): the project's folder and the member's, or "" when none holds it.
func (r sessionRig) memberFolder(ctx context.Context, fs sys.FS, slug string) (string, string) {
	entries, err := fs.ReadDir(r.Work)
	if err != nil {
		return "", ""
	}
	short := slug[strings.Index(slug, "/")+1:]
	for _, p := range entries {
		if !p.IsDir() || !strings.HasPrefix(p.Name(), "project.") {
			continue
		}
		for _, name := range []string{short, box.LongFolder(slug)} {
			dir := r.Work + "/" + p.Name() + "/" + name
			if info, err := fs.Stat(dir); err != nil || !info.IsDir() {
				continue
			}
			url, _, err := r.Run(ctx, dir, nil, "git", "remote", "get-url", "origin")
			if err == nil && strings.EqualFold(slugOfURL(url), slug) {
				return p.Name(), name
			}
		}
	}
	return "", ""
}

// slugOfURL is OWNER/REPO, the last two parts of a clone's origin (http://GATEWAY/OWNER/REPO.git).
func slugOfURL(url string) string {
	parts := strings.Split(strings.TrimSuffix(strings.TrimSpace(url), ".git"), "/")
	if len(parts) < 2 || parts[len(parts)-1] == "" || parts[len(parts)-2] == "" {
		return ""
	}
	return path.Join(parts[len(parts)-2], parts[len(parts)-1])
}
