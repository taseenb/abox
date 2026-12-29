package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// scriptStage unpacks the tree on stdin into a new mktemp directory of the login user's (never root), made 0755 once
// full (sandboxed host calls read it), and prints its path; a broken stream leaves nothing. A path outside the
// alphabet the client accepts back is refused first: the client could not name it to remove it.
const scriptStage = `t=${TMPDIR:-/tmp}; d=$(mktemp -d "${t%/}/abox-src.XXXXXX") || exit 1
case $d in *[!A-Za-z0-9._+/-]*) rm -rf "$d"; echo "abox: the temporary directory's path has characters that abox does not accept. Set TMPDIR to a simpler path" >&2; exit 1 ;; esac
if tar -xzf - -C "$d" && chmod 0755 "$d"; then printf '%s\n' "$d"; else rm -rf "$d"; exit 1; fi`

// stagedDir is a staging path's shape, checked before the client uses the box's answer and again before removing.
var stagedDir = regexp.MustCompile(`^/(?:[A-Za-z0-9._+-]+/)*abox-src\.[A-Za-z0-9]+$`)

func validStagedDir(dir string) bool {
	return len(dir) <= 200 && stagedDir.MatchString(dir) && !strings.Contains(dir, "..")
}

func (x *Executor) Stage(ctx context.Context, s sys.Session, box Box, tree Tree) (string, error) {
	out, err := x.Exec(ctx, s, Request{Box: box, Program: []string{"sh", "-c", scriptStage, "sh"}, Mode: ModeCapture, Stdin: bytes.NewReader(tree.Data)})
	if err != nil {
		var re *RemoteError
		if errors.As(err, &re) && re.Code != 255 {
			return "", fmt.Errorf("%s could not unpack the tree (exit %d). Its error is above", box.Name, re.Code)
		}
		return "", err
	}
	dir := strings.TrimSuffix(string(out.Stdout), "\n")
	if !strings.Contains(dir, "..") {
		dir = path.Clean(dir) // "/var/tmp//abox-src.X" (a TMPDIR that ends in a slash) is the same directory
	}
	if !validStagedDir(dir) {
		return "", fmt.Errorf("%s did not return the directory that the tree was unpacked into", box.Name)
	}
	return dir, nil
}

// Unstage refuses any path that is not the shape Stage returns: this is an `rm -rf`.
func (x *Executor) Unstage(ctx context.Context, s sys.Session, box Box, dir string) error {
	if !validStagedDir(dir) {
		return fmt.Errorf("not removing %q: it is not a staging directory", dir)
	}
	_, err := x.Exec(ctx, s, Request{Box: box, Program: []string{"rm", "-rf", "--", dir}, Mode: ModeCapture})
	return err
}
