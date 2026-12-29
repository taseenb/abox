package life

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// TrustedSource refuses a --source anyone but root and the admin could change: root runs it, so a writable tree would
// be root code execution. The source and every directory above it must belong to root, this user or SUDO_UID; none
// writable by others (but a sticky one above) or by a group of the service account; never in its home. The same
// holds for the whole tree (but .git and node_modules); no link is followed or may lead out. It returns the real path,
// so a link in the given one cannot be repointed after the check.
func TrustedSource(files sys.FS, getenv func(string) string, serviceHome, source string, serviceGIDs map[int]bool) (string, error) {
	real, err := files.Resolve(source)
	if err != nil {
		return "", fmt.Errorf("source directory not found: %s", source)
	}
	if home, err := files.Resolve(serviceHome); err == nil && (real == home || strings.HasPrefix(real, home+"/")) {
		return "", fmt.Errorf("refusing the source %s: it is in the service account's home (%s), so root would run code that account can change. Copy it somewhere else first, as abox -b BOX upgrade --source DIR does", source, serviceHome)
	}
	allowed := map[int]bool{0: true, os.Geteuid(): true}
	if n, err := strconv.Atoi(getenv("SUDO_UID")); err == nil && n >= 0 {
		allowed[n] = true
	}
	check := func(path string, info fs.FileInfo, above bool) error {
		uid, gid, ok := sys.FileOwner(info)
		if ok && !allowed[uid] {
			return fmt.Errorf("refusing the source %s: %s belongs to uid %d, so root would run code another account can change", source, path, uid)
		}
		mode := info.Mode()
		if mode&fs.ModeSymlink != 0 || above && mode&fs.ModeSticky != 0 {
			return nil
		}
		if mode.Perm()&0o002 != 0 {
			return fmt.Errorf("refusing the source %s: %s is writable by others, so root would run code another account can change", source, path)
		}
		if mode.Perm()&0o020 != 0 && ok && serviceGIDs[gid] {
			return fmt.Errorf("refusing the source %s: %s is writable by its group, which the service account is in, so root would run code that account can change", source, path)
		}
		return nil
	}
	for dir, above := filepath.Dir(real), true; ; dir = filepath.Dir(dir) {
		if info, err := files.Lstat(dir); err == nil {
			if err := check(dir, info, above); err != nil {
				return "", err
			}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	err = files.Walk(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("refusing the source %s: %s cannot be read (%v)", source, path, err)
		}
		if path != real && (d.Name() == ".git" || d.Name() == "node_modules") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil // never read a link or a file (a worktree's .git) there
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("refusing the source %s: %s cannot be read (%v)", source, path, err)
		}
		if err := check(path, info, false); err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := files.Resolve(path)
			if err != nil || target != real && !strings.HasPrefix(target, real+"/") {
				return fmt.Errorf("refusing the source %s: the link %s leads out of the tree", source, path)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return real, nil
}

// within: whether real, a resolved path, lies in dir as given or as its links resolve (a home that is a link
// to where the tree lies); a dir that does not resolve is compared as given.
func within(files sys.FS, real, dir string) bool {
	in := func(d string) bool { return real == d || strings.HasPrefix(real, d+"/") }
	if in(dir) {
		return true
	}
	resolved, err := files.Resolve(dir)
	return err == nil && resolved != "/" && in(resolved)
}

// sandboxHiddenDirs: the folders the extensions' sandbox hides from their code (ProtectHome=yes, ext.sandboxFlags).
var sandboxHiddenDirs = []string{"/home", "/root", "/run/user"}

// SandboxReadable refuses a source tree that the extensions' sandbox cannot read: as root, a call to an extension's
// code runs as an account of its own (DynamicUser, hostcall.Sandboxed) from the extension's folder in the tree, and a
// folder it cannot reach fails the call (systemd's exit 200). The tree must lie outside the folders the sandbox hides
// (/home, /root, /run/user, and homes, the ones it hides by name: hostcall.SandboxHomes), every folder
// above it must let other accounts in, the tree itself too, and every folder and file of its extensions/ be readable by
// them (but node_modules); the rest of the tree is root's alone (a checkout's private files stay so). Checked before
// any change (an install from a tree in the admin's home failed at its configuration). real is the tree's real
// path, as TrustedSource returns it.
func SandboxReadable(files sys.FS, source, real string, homes []string) error {
	where := "Unpack the release in a folder every account can read, such as /tmp or /opt, or install from your computer with abox install"
	for _, hidden := range sandboxHiddenDirs {
		if within(files, real, hidden) {
			return fmt.Errorf("refusing the source %s: it is under %s, which the extensions' sandbox hides from their code. %s", source, hidden, where)
		}
	}
	for _, home := range homes {
		if within(files, real, home) {
			return fmt.Errorf("refusing the source %s: it is in %s, a home the extensions' sandbox hides from their code. %s", source, home, where)
		}
	}
	for dir := filepath.Dir(real); ; dir = filepath.Dir(dir) {
		if info, err := files.Stat(dir); err == nil && info.Mode().Perm()&0o001 == 0 {
			return fmt.Errorf("refusing the source %s: %s does not let other accounts in (mode %04o), and the extensions' code is read by accounts of their own. %s", source, dir, info.Mode().Perm(), where)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	if info, err := files.Stat(real); err == nil && info.Mode().Perm()&0o005 != 0o005 {
		return fmt.Errorf("refusing the source %s: %s cannot be read by other accounts (mode %04o), and the extensions' code is read by accounts of their own. %s", source, real, info.Mode().Perm(), where)
	}
	extensions := filepath.Join(real, "extensions")
	if _, err := files.Stat(extensions); err != nil {
		return nil // a tree with no extension: nothing is read from it in the sandbox
	}
	return files.Walk(extensions, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("refusing the source %s: %s cannot be read (%v)", source, path, err)
		}
		if d.Name() == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("refusing the source %s: %s cannot be read (%v)", source, path, err)
		}
		need := fs.FileMode(0o004)
		if info.IsDir() {
			need = 0o005
		}
		if info.Mode()&fs.ModeSymlink == 0 && info.Mode().Perm()&need != need {
			return fmt.Errorf("refusing the source %s: %s cannot be read by other accounts (mode %04o), and the extensions' code is read by accounts of their own. %s", source, path, info.Mode().Perm(), where)
		}
		return nil
	})
}

func ServiceGroups(ctx context.Context, r sys.Runner, user string) map[int]bool {
	return serviceGroups(ctx, r, user)
}

func serviceGroups(ctx context.Context, r sys.Runner, user string) map[int]bool {
	gids := map[int]bool{}
	if e, ok := sys.LookupPasswd(ctx, r, user); ok {
		if n, err := strconv.Atoi(e.GID); err == nil {
			gids[n] = true
		}
	}
	if names, ok := sys.SupplementaryGroups(ctx, r, user); ok {
		for _, name := range names {
			if id, ok := sys.LookupGroupID(ctx, r, name); ok {
				if n, err := strconv.Atoi(id); err == nil {
					gids[n] = true
				}
			}
		}
	}
	return gids
}
