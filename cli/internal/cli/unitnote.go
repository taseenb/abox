package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// NoteBound: how long one folder's git may take for a picker's note.
const NoteBound = 5 * time.Second

// NoteAccount: whose session folders a picker's notes read: the person's account (its work folder, its git) and
// ext.DevEnviron's environment for that git.
type NoteAccount struct {
	Dev     box.DevAccount
	Environ []string
}

// UnitNote is a picker row's note (PickUnit's note, the session picker's and push's): "not opened yet", or the
// folder's branch and pending changes ("main · 3 changed files"); a project's members are counted together.
func UnitNote(ctx context.Context, e *Env, a NoteAccount, u box.SessionUnit) string {
	root := a.Dev.Work() + "/" + u.Folder
	if info, err := e.Session.FS.Stat(root); err != nil || !info.IsDir() {
		return "not opened yet"
	}
	branches, changed, read := map[string]bool{}, 0, 0
	for _, m := range u.Members {
		dir := root
		if m.Folder != "" {
			dir = root + "/" + m.Folder
		}
		branch, n, err := GitStatus(ctx, e, a, dir)
		if err != nil {
			continue
		}
		branches[branch], changed, read = true, changed+n, read+1
	}
	switch {
	case read == 0 && len(u.Members) > 0:
		return "its git status could not be read"
	case read == 0:
		return "opened"
	}
	where := fmt.Sprintf("%d repositories", read)
	if len(branches) == 1 {
		for b := range branches {
			where = b
		}
	}
	return where + " · " + changedFiles(changed)
}

func changedFiles(n int) string {
	switch n {
	case 0:
		return "no changes"
	case 1:
		return "1 changed file"
	}
	return fmt.Sprintf("%d changed files", n)
}

// GitStatus: the folder's branch and its changed files, git run as the person's account (its own folder), bounded.
func GitStatus(ctx context.Context, e *Env, a NoteAccount, dir string) (string, int, error) {
	args := append([]string{"-u", a.Dev.User, "--", "env", "-i"}, a.Environ...)
	// --no-optional-locks: a note never refreshes the index under index.lock, which a session's own git (or an agent's)
	// would then find taken
	args = append(args, "git", "--no-optional-locks", "-C", dir, "status", "--porcelain=v1", "--branch")
	// a new session: no fsmonitor of the person's gets the admin's terminal, and the timeout ends the group
	res, err := e.Runner.Run(ctx, sys.Cmd{Name: "runuser", Args: args, Timeout: NoteBound, NewSession: true})
	if err != nil || res.ExitCode != 0 {
		return "", 0, fmt.Errorf("git status in %s failed", dir)
	}
	lines := strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n")
	branch, n := "", 0
	for _, line := range lines {
		if head, ok := strings.CutPrefix(line, "## "); ok {
			branch, _, _ = strings.Cut(head, "...")
			branch = strings.TrimPrefix(branch, "No commits yet on ")
			continue
		}
		if line != "" {
			n++
		}
	}
	if branch == "" || strings.HasPrefix(branch, "HEAD") {
		branch = "detached"
	}
	return branch, n, nil
}
