package skillscmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

var commitRule = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// checkSource: a URL with a user or a password is refused, without repeating it: it would be recorded and shown. An SSH
// URL's user alone is no secret.
func checkSource(arg string) error {
	user := exttree.UserOf(arg)
	if user == "" || (strings.HasPrefix(arg, "ssh://") && !strings.Contains(user, ":")) {
		return nil
	}
	return errors.New("the URL must not hold a user or a password. Clone the repository yourself, and add its folder")
}

// readSource reads PATH, or clones GIT-URL[#SUBDIR] here; the recorded source is the path, or URL#SUBDIR@COMMIT.
func readSource(ctx context.Context, e *cli.Env, w where, arg string) ([]skills.Skill, string, error) {
	if !strings.Contains(arg, "://") {
		dir, err := filepath.Abs(arg)
		if err != nil {
			return nil, "", err
		}
		read, err := skills.ReadPath(e.FS, dir)
		return read, dir, err
	}
	url, sub, _ := strings.Cut(arg, "#")
	if sub != "" {
		if err := exttree.CheckPath(sub); err != nil {
			return nil, "", err
		}
	}
	cache := filepath.Join(w.home, ".abox", "cache", "skills")
	if e.BoxName == "" {
		// root on a box clones in a new folder of /tmp, not in the admin's home. Nothing is between the two: a folder
		// there could be another account's
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, "", err
		}
		cache = p.TmpDir
	}
	if err := syncstate.EnsureDirs(e.FS, cache); err != nil {
		return nil, "", fmt.Errorf("cannot make %s: %w", cache, err)
	}
	tmp, err := e.FS.MkdirTemp(cache, "abox-skills.*")
	if err != nil {
		return nil, "", fmt.Errorf("cannot make a folder to clone %s into: %w", url, err)
	}
	defer func() { _ = e.FS.RemoveAll(tmp) }()
	work := filepath.Join(tmp, "tree")
	env := []string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + tmp, "XDG_CONFIG_HOME=" + tmp,
		"PATH=" + e.Getenv("PATH")}
	git := func(dir string, args ...string) (string, error) {
		res, err := e.Runner.Run(ctx, sys.Cmd{Name: "git", Args: args, Dir: dir, Env: env, Timeout: 5 * time.Minute})
		switch {
		case errors.Is(err, sys.ErrNotFound):
			return "", errors.New("git is not installed on this machine. Install git, or clone the repository and add its folder")
		case err != nil:
			return "", err
		case !res.OK():
			line := strings.TrimSpace(string(res.Stderr))
			if i := strings.IndexByte(line, '\n'); i >= 0 {
				line = line[:i]
			}
			return "", fmt.Errorf("git could not clone %s: %s", url, line)
		}
		return strings.TrimSpace(string(res.Stdout)), nil
	}
	if _, err := git("", "clone", "--quiet", "--depth", "1", "--no-tags", "--single-branch", "--template=", "--", url, work); err != nil {
		return nil, "", err
	}
	commit, err := git(work, "rev-parse", "HEAD")
	if err != nil {
		return nil, "", err
	}
	if !commitRule.MatchString(commit) {
		return nil, "", fmt.Errorf("%s: git did not report the commit it checked out", url)
	}
	dir := work
	if sub != "" {
		dir = filepath.Join(work, filepath.FromSlash(sub))
		if resolved, err := e.FS.Resolve(dir); err != nil || !strings.HasPrefix(resolved+"/", mustResolve(e, work)+"/") {
			return nil, "", fmt.Errorf("%s has no folder %s", url, sub)
		}
	}
	read, err := skills.ReadPath(e.FS, dir)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %s", url, strings.ReplaceAll(err.Error(), work, "the repository"))
	}
	source := url
	if sub != "" {
		source += "#" + sub
	}
	return read, source + "@" + commit, nil
}

func mustResolve(e *cli.Env, dir string) string {
	r, err := e.FS.Resolve(dir)
	if err != nil {
		return dir
	}
	return r
}
