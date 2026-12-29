package ops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// session.prefs: the person's git identity and preferences, sent by their client on standard input
// (never on a command line), only when they changed. The identity is set once for the account (git config --global as
// the person); each file is written in the person's home as the person.

// MaxPrefsFile: the most bytes any preferences file may hold (the largest of the release's).
var MaxPrefsFile = func() int {
	n := 0
	for _, p := range box.ReleasePrefs() {
		n = max(n, p.Max)
	}
	return n
}()

// boxPref: the prefs file at path the box's installed harness manifests declare (box.HarnessSet.SessionPrefs, not
// the binary's table), ok false for another; paths, every such file.
func boxPref(path string) (pref box.ReleasePref, paths []string, ok bool) {
	for _, p := range box.Harnesses().SessionPrefs() {
		paths = append(paths, p.Path)
		if p.Path == path {
			pref, ok = p, true
		}
	}
	return pref, paths, ok
}

// PrefsSize: n bytes as the words say it ("16 KiB", "100 bytes").
func PrefsSize(n int) string {
	if n >= 1<<10 && n%(1<<10) == 0 {
		return strconv.Itoa(n>>10) + " KiB"
	}
	return strconv.Itoa(n) + " bytes"
}

func init() {
	register(&Op{Name: "session.prefs", Write: true, Root: true, Sensitive: true, NoPage: true, CLIOnly: true, Timeout: time.Minute,
		Decode: strict[SessionPrefsArgs], Run: typed(sessionPrefs), AuditArgs: prefsAudit})
}

// SessionPrefsArgs: the identity and the files (a session prefs path, box.HarnessSet.SessionPrefs, to its content in base64).
type SessionPrefsArgs struct {
	GitName  string            `json:"git_name"`
	GitEmail string            `json:"git_email"`
	Files    map[string]string `json:"files,omitempty"`
}

// SessionPrefsSet: what was set (user.name, user.email, then each file's path).
type SessionPrefsSet struct {
	Set []string `json:"set"`
}

// prefsAudit records which fields came, never their values.
func prefsAudit(args any) map[string]any {
	a, ok := args.(SessionPrefsArgs)
	if !ok {
		return map[string]any{}
	}
	files := make([]string, 0, len(a.Files))
	for k := range a.Files {
		if _, _, ok := boxPref(k); ok {
			files = append(files, k)
		}
	}
	sort.Strings(files)
	return map[string]any{"git_name": a.GitName != "", "git_email": a.GitEmail != "", "files": files}
}

// identityLine: a value fit for one git config line.
func identityLine(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\n\r\x00") && len(s) <= 256
}

func sessionPrefs(ctx context.Context, d Deps, a SessionPrefsArgs) (*SessionPrefsSet, error) {
	if !identityLine(a.GitName) || !identityLine(a.GitEmail) {
		return nil, BadRequest("session.prefs needs the git identity: a name and an email, each on one line")
	}
	files := map[string][]byte{}
	for path, b64 := range a.Files {
		pref, paths, ok := boxPref(path)
		if !ok {
			return nil, BadRequest("session.prefs writes only %s, not %q", strings.Join(paths, ", "), path)
		}
		if len(b64) > base64.StdEncoding.EncodedLen(pref.Max) {
			return nil, BadRequest("%s holds more than %s", path, PrefsSize(pref.Max))
		}
		data, err := base64.StdEncoding.DecodeString(b64)
		switch {
		case err != nil:
			return nil, BadRequest("%s is not base64", path)
		case len(data) > pref.Max:
			return nil, BadRequest("%s holds more than %s", path, PrefsSize(pref.Max))
		case pref.JSON && !json.Valid(data):
			return nil, BadRequest("%s does not hold valid JSON", path)
		}
		files[path] = data
	}
	rig, err := sessionRigOf(ctx, d)
	if err != nil {
		return nil, err
	}
	res := &SessionPrefsSet{Set: []string{}}
	for _, kv := range [][2]string{{"user.name", strings.TrimSpace(a.GitName)}, {"user.email", strings.TrimSpace(a.GitEmail)}} {
		if _, errOut, err := rig.Run(ctx, "/", nil, "git", "config", "--global", kv[0], kv[1]); err != nil {
			return nil, &Error{Kind: KindFailed, Detail: fmt.Sprintf("cannot set %s for the person's account: %s", kv[0], lastLine(errOut, err)), Err: err}
		}
		res.Set = append(res.Set, kv[0])
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := rig.WriteHome(p, files[p]); err != nil {
			return nil, &Error{Kind: KindFailed, Detail: fmt.Sprintf("cannot write ~/%s for the person's account: %v", p, err), Err: err}
		}
		res.Set = append(res.Set, p)
	}
	return res, nil
}

// identity: whether the person's global git config holds a name and an email (read as the person).
func (r sessionRig) identity(ctx context.Context) bool {
	for _, key := range []string{"user.name", "user.email"} {
		out, _, err := r.Run(ctx, "/", nil, "git", "config", "--global", "--get", key)
		if err != nil || strings.TrimSpace(out) == "" {
			return false
		}
	}
	return true
}

// homeWriter writes rel in dev's home as dev (0600), each missing folder made dev's (0700), through the home's opener
// that follows no link.
func homeWriter(ctx context.Context, d Deps, dev box.DevAccount) func(rel string, data []byte) error {
	return func(rel string, data []byte) error {
		uid, gid := -1, -1
		if !testhooks.Test(d.S.Getenv) {
			u, err := strconv.Atoi(dev.UID)
			g, ok := sys.LookupGroupID(ctx, d.S.Runner, dev.Group)
			gn, gerr := strconv.Atoi(g)
			if err != nil || !ok || gerr != nil {
				return fmt.Errorf("the account %s has no known user or group id", dev.User)
			}
			uid, gid = u, gn
		}
		home, err := sys.OpenHome(dev.Home, uid, gid)
		if err != nil {
			return err
		}
		defer func() { _ = home.Close() }()
		path := filepath.Join(dev.Home, rel)
		var dirs []string
		for dir := filepath.Dir(path); dir != dev.Home && dir != "/" && dir != "."; dir = filepath.Dir(dir) {
			dirs = append([]string{dir}, dirs...)
		}
		for _, dir := range dirs {
			if _, err := home.Lstat(dir); err != nil {
				if err := home.EnsureDir(dir, 0o700); err != nil {
					return err
				}
			}
		}
		return home.WriteFile(path, data, 0o600)
	}
}
