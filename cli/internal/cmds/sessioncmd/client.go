package sessioncmd

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// NoIdentityCode: the box's exit when a first clone needs the person's git identity and the account has none; a
// client then sends it (session.prefs) and opens again, once.
const NoIdentityCode = 75

// PrefsDigestFile: the digest of the last session.prefs this client sent to a box, under ~/.abox/state/BOX.
const PrefsDigestFile = "session-prefs.sha256"

// clientRun: a session from a client. The git identity is checked here, before ssh; the identity and the harness's
// prefs go to the box apart (session.prefs, on standard input) when they differ from what was sent last, or when the
// box refuses a first clone for want of them; the session's own command line carries neither.
func clientRun(client *remote.Client) func(ctx context.Context, e *cli.Env, boxName string, args []string, send func([]string) (cli.Result, error)) (cli.Result, error) {
	return func(ctx context.Context, e *cli.Env, boxName string, args []string, send func([]string) (cli.Result, error)) (cli.Result, error) {
		r, err := ParseOpen(args)
		if err != nil {
			return send(args) // the box refuses it, and says why
		}
		if e.NoTerminalForBox(false) != "" {
			return send(args) // refused before ssh (TerminalOnly), so nothing is sent first
		}
		prefs, err := clientPrefs(ctx, e, boxName, r)
		if err != nil {
			return nil, err
		}
		digest := prefsLine(prefs).digest()
		sent := false
		if digest != lastDigest(e, boxName) {
			if err := sendPrefs(ctx, e, client, boxName, prefs, digest); err != nil {
				return nil, err
			}
			sent = true
		}
		res, err := send(args)
		if boxExit(err) != NoIdentityCode {
			return res, err
		}
		if !sent {
			if err := sendPrefs(ctx, e, client, boxName, prefs, digest); err != nil {
				return nil, err
			}
			if res, err = send(args); boxExit(err) != NoIdentityCode {
				return res, err
			}
		}
		// the box says nothing for a client (noIdentity): the words are this machine's
		return res, &flow.ExitError{Code: NoIdentityCode, Err: fmt.Errorf("the box did not keep your git name and email, "+
			"which the first open of a repository needs to clone it. Run %s again", againOf(e, boxName, r))}
	}
}

// againOf: the session's command in this machine's form for boxName (abox -b BOX VERB UNIT), to run again.
func againOf(e *cli.Env, boxName string, r OpenRequest) string {
	again := e.BoxHint(boxName) + aliasOf(r.Harness)
	if r.Unit != "" {
		again += " " + r.Unit
	}
	return again
}

// boxExit: the box's exit status in err (0 when none is known).
func boxExit(err error) int {
	if code, ok := remote.ExitCodeOf(err); ok {
		return code
	}
	var ex *flow.ExitError
	if errors.As(err, &ex) {
		return ex.Code
	}
	return 0
}

// clientPrefs: this machine's git identity (refused when git config lacks it, the call to run again in this machine's
// form for boxName) and the harness's prefs (its release table's, the session block's).
func clientPrefs(ctx context.Context, e *cli.Env, boxName string, r OpenRequest) (ops.SessionPrefsArgs, error) {
	var a ops.SessionPrefsArgs
	for _, k := range []struct {
		key, example string
		into         *string
	}{{"user.name", `"YOUR NAME"`, &a.GitName}, {"user.email", "YOU@EXAMPLE.COM", &a.GitEmail}} {
		v := gitConfig(ctx, e, k.key)
		if v == "" {
			return a, fmt.Errorf("git has no %s on this computer. Run git config --global %s %s, then run %s again.", k.key, k.key, k.example, againOf(e, boxName, r))
		}
		*k.into = v
	}
	for _, p := range releaseHarness(r.Harness).Prefs {
		if b := prefsFile(e, p); b != nil {
			if a.Files == nil {
				a.Files = map[string]string{}
			}
			a.Files[p.Path] = base64.StdEncoding.EncodeToString(b)
		}
	}
	return a, nil
}

// aliasOf: the word a person types for harness id (its release alias).
func aliasOf(id string) string {
	for word, h := range box.ReleaseAliases {
		if h == id {
			return word
		}
	}
	return id
}

// releaseHarness: what the client knows of release harness id (the zero value for another).
func releaseHarness(id string) box.ReleaseHarness {
	for _, h := range box.ReleaseHarnesses {
		if h.ID == id {
			return h
		}
	}
	return box.ReleaseHarness{}
}

type prefsLine ops.SessionPrefsArgs

func (p prefsLine) digest() string {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func digestPath(e *cli.Env, boxName string) string {
	home := e.Getenv("HOME")
	if !filepath.IsAbs(home) || boxName == "" || strings.ContainsAny(boxName, `/\`) || boxName == "." || boxName == ".." {
		return ""
	}
	return filepath.Join(home, ".abox", "state", boxName, PrefsDigestFile)
}

// lastDigest: the digest of the last prefs sent to boxName, "" when none was.
func lastDigest(e *cli.Env, boxName string) string {
	path := digestPath(e, boxName)
	if path == "" {
		return ""
	}
	b, err := e.FS.ReadFileLimit(path, 256)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// sendPrefs asks the box's session.prefs as root (`abox admin op session.prefs`), the line on its standard input,
// never on its command line; on success the digest is kept for the next open.
func sendPrefs(ctx context.Context, e *cli.Env, client *remote.Client, boxName string, a ops.SessionPrefsArgs, digest string) error {
	if client == nil {
		return errors.New("this build cannot reach a box")
	}
	b, err := client.Box(boxName)
	if err != nil {
		return err
	}
	_, err = opverb.BoxOp(ctx, e, client, b, []string{"session.prefs"}, a)
	var refused *ops.Error
	if errors.As(err, &refused) {
		return errors.New(refused.Detail)
	}
	if err != nil {
		return err
	}
	if path := digestPath(e, boxName); path != "" {
		if err := e.FS.EnsureDir(filepath.Dir(path), 0o700); err == nil {
			_ = e.FS.WriteFile(path, []byte(digest+"\n"), 0o600)
		}
	}
	return nil
}

// gitConfig: the value of git config --get key on this machine, "" when git, the key or a plain value is missing.
func gitConfig(ctx context.Context, e *cli.Env, key string) string {
	res, err := e.Runner.Run(ctx, sys.Cmd{Name: "git", Args: []string{"config", "--get", key}})
	if err != nil || res.ExitCode != 0 {
		return ""
	}
	v := strings.TrimSpace(string(res.Stdout))
	if !plain(v) || len(v) > 256 {
		return ""
	}
	return v
}

// prefsPath: the person's file rel (REL in the home) on this machine: under .config/, in $XDG_CONFIG_HOME when that is
// set; else in $HOME.
func prefsPath(e *cli.Env, rel string) string {
	if rest, ok := strings.CutPrefix(rel, ".config/"); ok {
		if dir := e.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
			return filepath.Join(dir, filepath.FromSlash(rest))
		}
	}
	if home := e.Getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, filepath.FromSlash(rel))
	}
	return ""
}

// prefsFile: the person's file p when it exists, holds at most p.Max bytes and, when p.JSON, valid JSON; otherwise
// nil, with a warning for a file that is there but cannot go.
func prefsFile(e *cli.Env, p box.ReleasePref) []byte {
	path := prefsPath(e, p.Path)
	if path == "" {
		return nil
	}
	b, err := e.FS.ReadFileLimit(path, int64(p.Max))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.Is(err, sys.ErrTooLarge):
		warn(e, "%s is larger than %s, so the session opens without it", path, ops.PrefsSize(p.Max))
		return nil
	case err != nil:
		warn(e, "could not read %s, so the session opens without it: %v", path, err)
		return nil
	case p.JSON && !json.Valid(b):
		warn(e, "%s is not valid JSON, so the session opens without it", path)
		return nil
	}
	return b
}

func warn(e *cli.Env, format string, args ...any) {
	fmt.Fprintf(e.Err, "abox: warning: %s\n", fmt.Sprintf(format, args...))
}
