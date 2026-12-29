package exttree

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// GitSource is `https://HOST/PATH[@REF]`; Ref a branch, tag or commit; Path the extension's subfolder.
type GitSource struct {
	URL  string
	Ref  string
	Path string
}

const maxPath = 512

// CheckPath: a clean relative subfolder (no `..`, empty or left-out part); links are refused at read.
func CheckPath(p string) error {
	bad := func(why string) error { return fmt.Errorf("--path %q: %s", p, why) }
	switch {
	case p == "":
		return bad("empty")
	case len(p) > maxPath:
		return bad(fmt.Sprintf("longer than %d bytes", maxPath))
	case strings.HasPrefix(p, "/") || filepath.IsAbs(p):
		return bad("an absolute path: a folder inside the repository, relative to its root")
	case strings.Contains(p, "\\"):
		return bad("a backslash: parts are separated by /")
	}
	for _, c := range p {
		if c < 0x20 || c == 0x7f {
			return bad("a control character")
		}
	}
	for _, part := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		switch {
		case part == "..":
			return bad("a `..`: the folder must be inside the repository")
		case part == "" || part == ".":
			return bad("an empty part or a `.`")
		case leftOutPart(part):
			return bad(fmt.Sprintf("%s is a part the tree leaves out (a dot-path or node_modules)", part))
		}
	}
	return nil
}

// insideClone: folder p of the checkout, each part a folder, never a link (one could lead out of the clone).
func insideClone(fsys sys.FS, work, p string) (string, error) {
	dir := work
	for _, part := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		dir = filepath.Join(dir, part)
		info, err := fsys.Lstat(dir)
		switch {
		case err != nil:
			return "", fmt.Errorf("--path %s: the repository has no folder %s", p, p)
		case info.Mode()&fs.ModeSymlink != 0:
			return "", fmt.Errorf("--path %s: %s is a symbolic link. Give a real folder inside the repository, not a link", p, part)
		case !info.IsDir():
			return "", fmt.Errorf("--path %s: %s is not a folder", p, part)
		}
	}
	return dir, nil
}

// allowFileURLs lets file:// URLs through for the tests' local repositories only (testhooks_on.go); never a release.
var allowFileURLs = false

func IsGitURL(from string) bool { return strings.Contains(from, "://") }

// UserOf is the user part of a URL with its @ (USER@ or USER:PASSWORD@), "" when it has none.
func UserOf(url string) string {
	_, rest, _ := strings.Cut(url, "://")
	authority, _, _ := strings.Cut(rest, "/")
	return authority[:strings.LastIndex(authority, "@")+1]
}

// ParseGit: the ref follows the last @; userinfo, query, fragment or another scheme is refused.
func ParseGit(s string) (GitSource, error) {
	scheme, rest, found := strings.Cut(s, "://")
	https := found && (scheme == "https" || (scheme == "file" && allowFileURLs))
	switch user := UserOf(s); { // a URL with a user is not repeated: it may hold a password
	case user != "" && !https:
		return GitSource{}, errors.New("only https URLs of public repositories are allowed")
	case user != "":
		return GitSource{}, errors.New("the URL must not hold a user or a password. Only public repositories are allowed")
	case !https:
		return GitSource{}, fmt.Errorf("%s: only https URLs of public repositories are allowed", s)
	}
	authority, p, _ := strings.Cut(rest, "/")
	switch {
	case authority == "" && scheme == "https":
		return GitSource{}, fmt.Errorf("%s: no host", s)
	case strings.Contains(s, "#"):
		return GitSource{}, fmt.Errorf("%s: the URL must not have a fragment. Put a ref after an @, as in URL@REF", s)
	case strings.Contains(s, "?"):
		return GitSource{}, fmt.Errorf("%s: the URL must not have a query. Put a ref after an @, as in URL@REF", s)
	}
	src := GitSource{URL: s}
	if i := strings.LastIndex(p, "@"); i >= 0 {
		src.URL, src.Ref = scheme+"://"+authority+"/"+p[:i], p[i+1:]
		if strings.Contains(p[:i], "@") {
			return GitSource{}, fmt.Errorf("%s: one @ only, before the ref (URL@REF)", s)
		}
		if src.Ref == "" {
			return GitSource{}, fmt.Errorf("%s: an empty ref after the @", s)
		}
		if commitPattern(src.Ref) {
			src.Ref = strings.ToLower(src.Ref)
		} else if err := CheckRef(src.Ref); err != nil {
			return GitSource{}, fmt.Errorf("%s: %w", s, err)
		}
	}
	u, err := url.Parse(src.URL)
	if err != nil {
		return GitSource{}, fmt.Errorf("%s: not a URL", s)
	}
	if strings.Trim(u.Path, "/") == "" {
		return GitSource{}, fmt.Errorf("%s: no repository in the URL (https://HOST/OWNER/REPO)", s)
	}
	return src, nil
}

func (g GitSource) String() string {
	if g.Ref == "" {
		return g.URL
	}
	return g.URL + "@" + g.Ref
}

func (g GitSource) IsCommit() bool { return commitPattern(g.Ref) }

func commitPattern(ref string) bool {
	if len(ref) != 40 && len(ref) != 64 {
		return false
	}
	for _, c := range ref {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// CheckRef is `git check-ref-format --allow-onelevel` in Go plus no leading dash (never an option).
func CheckRef(ref string) error {
	bad := func(why string) error { return fmt.Errorf("%q is not a valid git ref: %s", ref, why) }
	switch {
	case ref == "" || ref == "@":
		return bad("empty")
	case strings.HasPrefix(ref, "-"):
		return bad("it starts with a dash")
	case strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.Contains(ref, "//"):
		return bad("an empty part between slashes")
	case strings.HasSuffix(ref, "."):
		return bad("it ends with a dot")
	case strings.Contains(ref, ".."):
		return bad("two dots in a row")
	case strings.Contains(ref, "@{"):
		return bad("@{ in it")
	case strings.ContainsAny(ref, " ~^:?*[\\"):
		return bad(`a space or one of ~ ^ : ? * [ \`)
	}
	for _, c := range ref {
		if c < 0x20 || c == 0x7f {
			return bad("a control character")
		}
	}
	for _, part := range strings.Split(ref, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return bad("a part that starts with a dot or ends with .lock")
		}
	}
	return nil
}

var errNotPublic = errors.New("only public repositories are allowed. Clone it yourself and add the folder")

const gitTimeout = 5 * time.Minute

// gitEnv is added to what git inherits (a proxy variable must reach it): no prompt, credential, user or system
// configuration, LFS or protocol switch. HOME and XDG_CONFIG_HOME point at an empty private folder (git's HTTP layer
// reads $HOME/.netrc); set, never unset: without HOME libcurl reads the passwd home.
var gitEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/usr/bin/false", "SSH_ASKPASS=/usr/bin/false", "GIT_CONFIG_GLOBAL=/dev/null",
	"GIT_CONFIG_NOSYSTEM=1", "GIT_LFS_SKIP_SMUDGE=1", "GIT_PROTOCOL_FROM_USER=0"}

// gitUnset: inherited variables that would point git elsewhere.
var gitUnset = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_CEILING_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	"GIT_EXEC_PATH", "GIT_TEMPLATE_DIR", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_PROXY_COMMAND", "GIT_ALLOW_PROTOCOL", "NETRC", "CURL_HOME"}

func homeEnv(home string) []string {
	return append(slices.Clip(gitEnv), "HOME="+home, "XDG_CONFIG_HOME="+home)
}

// Clone fetches src into a new private folder below parent, reads the tree and removes the folder. A commit id is
// fetched by itself. The tree is read without git (its listing would read the clone's own configuration).
func Clone(ctx context.Context, s sys.Session, src GitSource, parent string) (Tree, string, error) {
	tmp, err := s.FS.MkdirTemp(parent, "abox-ext-clone.*")
	if err != nil {
		return Tree{}, "", fmt.Errorf("cannot make a folder to clone %s into: %w", src, err)
	}
	defer func() { _ = s.FS.RemoveAll(tmp) }()
	home := filepath.Join(tmp, "home")
	if err := s.FS.EnsureDir(home, 0o700); err != nil {
		return Tree{}, "", fmt.Errorf("cannot make a folder to clone %s into: %w", src, err)
	}
	g := gitRun{s: s, src: src, env: homeEnv(home)}
	work := filepath.Join(tmp, "tree")
	if src.IsCommit() {
		if _, err := g.run(ctx, "", time.Minute, "init", "--quiet", "--template=", work); err != nil {
			return Tree{}, "", err
		}
		if _, err := g.run(ctx, work, gitTimeout, "fetch", "--quiet", "--depth", "1", "--no-tags", "--", src.URL, src.Ref); err != nil {
			return Tree{}, "", err
		}
		if _, err := g.run(ctx, work, time.Minute, "checkout", "--quiet", "--detach", "FETCH_HEAD"); err != nil {
			return Tree{}, "", err
		}
	} else {
		args := []string{"clone", "--quiet", "--depth", "1", "--no-tags", "--single-branch", "--template="}
		if src.Ref != "" {
			args = append(args, "--branch", src.Ref)
		}
		if _, err := g.run(ctx, "", gitTimeout, append(args, "--", src.URL, work)...); err != nil {
			return Tree{}, "", err
		}
	}
	out, err := g.run(ctx, work, time.Minute, "rev-parse", "HEAD")
	if err != nil {
		return Tree{}, "", err
	}
	commit := strings.TrimSpace(out)
	if !commitPattern(commit) {
		return Tree{}, "", fmt.Errorf("%s: git named no commit for the checkout", src)
	}
	dir := work
	if src.Path != "" {
		if err := CheckPath(src.Path); err != nil {
			return Tree{}, "", err
		}
		if dir, err = insideClone(s.FS, work, src.Path); err != nil {
			return Tree{}, "", fmt.Errorf("%s: %w", src, err)
		}
	}
	tree, err := readFolder(s.FS, dir, dotPath)
	if err != nil {
		return Tree{}, "", fmt.Errorf("%s: %w", src, err)
	}
	return tree, commit, nil
}

type gitRun struct {
	s   sys.Session
	src GitSource
	env []string
}

func (g gitRun) run(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	s, src := g.s, g.src
	cfg := []string{"-c", "credential.helper=", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}
	if allowFileURLs && strings.HasPrefix(src.URL, "file://") {
		cfg = append(cfg, "-c", "protocol.file.allow=always")
	}
	cfg = append(cfg, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "submodule.recurse=false",
		"-c", "http.followRedirects=false")
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: "git", Args: append(cfg, args...), Dir: dir, Env: g.env, Unset: gitUnset,
		Timeout: timeout, NewProcessGroup: true})
	switch {
	case errors.Is(err, sys.ErrNotFound):
		return "", errors.New("git is not installed here. Install git, or download the repository and add its folder")
	case err != nil:
		return "", fmt.Errorf("could not fetch %s: %w", src, err)
	case res.Signal != "" || ctx.Err() != nil:
		return "", fmt.Errorf("could not fetch %s: git took longer than %s and was stopped", src, timeout)
	case !res.OK():
		return "", gitRefusal(src, string(res.Stderr), res.ExitCode)
	}
	return string(res.Stdout), nil
}

func gitRefusal(src GitSource, stderr string, code int) error {
	line := gitLine(stderr)
	if line == "" {
		line = fmt.Sprintf("git exited %d", code)
	}
	lower := strings.ToLower(stderr)
	var why string
	switch {
	case strings.Contains(lower, "could not read username"), strings.Contains(lower, "authentication failed"),
		strings.Contains(lower, "returned error: 401"), strings.Contains(lower, "returned error: 403"):
		why = errNotPublic.Error()
	case strings.Contains(lower, "not our ref"), strings.Contains(lower, "unadvertised object"):
		why = fmt.Sprintf("no commit %s in %s (a branch or tag must reach it)", src.Ref, src.URL)
	case strings.Contains(lower, "not found in upstream"):
		why = fmt.Sprintf("no branch or tag %s in %s", src.Ref, src.URL)
	default:
		why = "could not fetch " + src.String()
	}
	return fmt.Errorf("%s (git: %s)", why, line)
}

func gitLine(stderr string) string {
	var fatal, failed, last string
	for _, l := range strings.Split(stderr, "\n") {
		switch l = strings.TrimSpace(l); {
		case l == "":
		case fatal == "" && strings.HasPrefix(l, "fatal:"):
			fatal = l
		case failed == "" && strings.HasPrefix(l, "error:"):
			failed = l
		default:
			last = l
		}
	}
	return cmp.Or(fatal, failed, last)
}
