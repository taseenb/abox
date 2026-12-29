package apply

import (
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The host policy the doctor and the installer's preflight both check: a code-host CLI's login (gh, glab, tea) or git's
// plain credential files in the service account's or the agents' home would hand the agents a credential.

type AccountFileState int

const (
	AccountFileMissing AccountFileState = iota
	AccountFileUnreadable
	AccountFileOK
)

const accountReadLimit = 1 << 20

// ReadAccountFile reads a file the service account controls through sys.Home (no link out, bounded). Absent or not a
// regular file is missing; any other failure is unreadable and must be reported, never taken for "nothing there".
func ReadAccountFile(files sys.FS, homeDir, path string) ([]byte, AccountFileState) {
	home, err := sys.OpenHome(homeDir, -1, -1)
	if err != nil {
		if _, statErr := files.Lstat(homeDir); errors.Is(statErr, fs.ErrNotExist) {
			return nil, AccountFileMissing
		}
		return nil, AccountFileUnreadable
	}
	defer func() { _ = home.Close() }()
	if info, err := home.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return nil, AccountFileUnreadable
	}
	info, err := home.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return nil, AccountFileMissing
	case err != nil:
		return nil, AccountFileUnreadable
	case !info.Mode().IsRegular():
		return nil, AccountFileMissing
	}
	data, err := home.ReadRegularLimit(path, accountReadLimit)
	if err != nil {
		return nil, AccountFileUnreadable
	}
	return data, AccountFileOK
}

// loginFile: a code-host tool's login file, its credential part, and how to log out.
type loginFile struct {
	path   string // under the home
	what   string // what the file holds when it is a login ("an OAuth token")
	none   string // the clean file's detail ("has no OAuth token")
	held   *regexp.Regexp
	logout string // the command that removes the login (sudo -u USER -H ...), "" when the file itself goes
}

var loginFiles = []loginFile{
	{path: ".config/gh/hosts.yml", what: "an OAuth token", none: "has no OAuth token",
		held: regexp.MustCompile(`(?m)^[\t\v\f\r ]*oauth_token:[\t\v\f\r ]*["']?[^\t\n\v\f\r "']+`), logout: "gh auth logout --hostname github.com"},
	{path: ".config/glab-cli/config.yml", what: "a token", none: "has no token",
		held: regexp.MustCompile(`(?m)^[\t\v\f\r ]*token:[\t\v\f\r ]*["']?[^\t\n\v\f\r "']+`), logout: "glab auth logout"},
	{path: ".config/tea/config.yml", what: "a token", none: "has no token",
		held: regexp.MustCompile(`(?m)^[\t\v\f\r -]*token:[\t\v\f\r ]*["']?[^\t\n\v\f\r "']+`), logout: "tea logout"},
	{path: ".git-credentials", what: "a credential", none: "has no credential",
		held: regexp.MustCompile(`(?m)^[\t ]*[a-z][a-z0-9+.-]*://[^\s/@]*:[^\s/@]+@`)},
	{path: ".netrc", what: "a password", none: "has no password",
		held: regexp.MustCompile(`(^|\s)password\s+\S`)},
}

func uncheckable(files sys.FS, home, file string) string {
	rel, err := filepath.Rel(home, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	path := home
	for _, part := range strings.Split(rel, "/") {
		path = filepath.Join(path, part)
		info, err := files.Lstat(path)
		if err != nil {
			return ""
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0 && path == file:
			return "it is a symbolic link"
		case info.Mode()&fs.ModeSymlink != 0:
			return path + " is a symbolic link"
		case path == file && info.Mode().IsRegular() && info.Size() > accountReadLimit:
			return "it is larger than 1 MiB"
		}
	}
	return ""
}

// CodeHostLoginPolicy tests only whether a credential is present; each file is read through sys.Home and never printed.
// The agents' home is checked too.
func CodeHostLoginPolicy(files sys.FS, p box.Paths, agents box.AgentAccount) (status, detail string) {
	status, detail = loginsOf(files, p.Home, p.User, false)
	if agents.Home == "" || agents.Home == p.Home {
		return status, detail
	}
	if theirs, why := loginsOf(files, agents.Home, agents.User, true); policyRank[theirs] > policyRank[status] {
		return theirs, why
	}
	return status, detail
}

var policyRank = map[string]int{"ok": 0, "warn": 1, "fail": 2}

// loginsOf: the worst of the home's login files (first on a tie); all missing is "no code-host login".
func loginsOf(files sys.FS, home, user string, agents bool) (status, detail string) {
	status = ""
	for _, lf := range loginFiles {
		s, d, there := loginOf(files, home, user, agents, lf)
		if there && (status == "" || policyRank[s] > policyRank[status]) {
			status, detail = s, d
		}
	}
	if status != "" {
		return status, detail
	}
	if agents {
		return "ok", "no code-host login in the home of the agents' account"
	}
	return "ok", "no code-host login in the service account's home"
}

func loginOf(files sys.FS, home, user string, agents bool, lf loginFile) (status, detail string, there bool) {
	file := filepath.Join(home, lf.path)
	held := "a code-host credential in plain text beside the sealed one"
	through := "a code-host credential there would be plain text beside the sealed one"
	if agents {
		held = "the agents would hold a code-host credential"
		through = "the agents would hold a code-host credential through it"
	}
	data, state := ReadAccountFile(files, home, file)
	switch {
	case state == AccountFileMissing:
		return "", "", false
	case state == AccountFileUnreadable:
		// the tool follows the account's link (root never does): a link or an oversized file may hand the agents a credential
		if why := uncheckable(files, home, file); why != "" {
			return "fail", file + " cannot be checked (" + why + "); " + through + ", so install and upgrade are refused until it is removed", true
		}
		return "warn", file + " is not readable. Check that it holds no credential", true
	case lf.held.Match(data):
		fix := "rm " + file
		if lf.logout != "" {
			fix = "sudo -u " + user + " -H " + lf.logout
		}
		return "fail", file + " contains " + lf.what + ": " + held + ", so install and upgrade are refused until it is removed: " + fix, true
	}
	return "ok", file + " " + lf.none, true
}
