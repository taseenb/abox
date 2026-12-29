package life

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// The person's work folder (~abox-dev/work: the person's session clones, their own work, written by hand) goes with
// the person's home. The uninstall treats it as it treats the agents' workspace: the plan counts it, the confirmation
// refuses it without --yes or --keep-workspace DIR, and --keep-workspace DIR copies it into DIR/person.

// keptFolder is a folder --keep-workspace copies: the account's home and name, the folder, and its words.
type keptFolder struct {
	home, user, dir string
	what, items     string // "the workspace", "workspace clone(s)"
}

// agentsWorkspace: the agents' workspace (the service account's on a box without the agents' account).
func (u *Uninstall) agentsWorkspace() keptFolder {
	home, user := u.workspaceOwner()
	return keptFolder{home: home, user: user, dir: home + "/workspace", what: "the workspace", items: "workspace clone(s)"}
}

// personWork: the person's work folder; none on a box without the person's account.
func (u *Uninstall) personWork() (keptFolder, bool) {
	if u.devName == "" || u.devHome == "" {
		return keptFolder{}, false
	}
	return keptFolder{home: u.devHome, user: u.devName, dir: u.devHome + "/work", what: "the person's work folder",
		items: "work folder(s) of the person"}, true
}

// personWorkEntries: the person's work folders, sorted; none when the folder is missing or a link.
func (u *Uninstall) personWorkEntries() []string {
	if f, ok := u.personWork(); ok {
		return u.folderEntries(f)
	}
	return nil
}

// personWorkCopy is where --keep-workspace DEST copies the person's work folders.
func personWorkCopy(dest string) string { return filepath.Join(dest, "person") }

// planPersonWork: the plan's line for the person's work folders, "" when there are none or the account is kept.
func (u *Uninstall) planPersonWork() string {
	f, ok := u.personWork()
	work := u.personWorkEntries()
	if !ok || u.Opt.KeepAccount || len(work) == 0 {
		return ""
	}
	what := fmt.Sprintf("%d work folder(s) of the person in %s: %s", len(work), f.dir, words(work))
	if u.Opt.KeepWorkspace != "" {
		what += ", copied to " + personWorkCopy(u.Opt.KeepWorkspace) + " first"
	}
	return what
}

// refusePersonWork: without a terminal's yes, --yes or --keep-workspace, the person's work is not removed.
func (u *Uninstall) refusePersonWork() error {
	if u.Opt.KeepAccount || u.Opt.KeepWorkspace != "" || u.Opt.Yes || len(u.personWorkEntries()) == 0 {
		return nil
	}
	return errors.New("the person's work folders are not removed without confirmation. Run the command again with --yes or --keep-workspace DIR")
}

// copyPersonWork copies the person's work folders into DEST/person, the agents' workspace's way.
func (u *Uninstall) copyPersonWork(dest string) error {
	f, ok := u.personWork()
	if !ok || len(u.folderEntries(f)) == 0 {
		return nil
	}
	return u.copyFolder(f, personWorkCopy(dest))
}

// copiedLine: the workspace phase's line once DEST exists.
func (u *Uninstall) copiedLine(dest string) string {
	person := personWorkCopy(dest)
	if len(u.personWorkEntries()) == 0 || !u.exists(person) {
		return "Copied the workspace clones to " + dest
	}
	if len(u.workspaceEntries()) == 0 {
		return "Copied the person's work folders to " + person
	}
	return "Copied the workspace clones to " + dest + " and the person's work folders to " + person
}

func (u *Uninstall) workspaceOwner() (string, string) {
	if u.wsHome != "" {
		return u.wsHome, u.wsUser
	}
	return u.P.Home, u.P.User
}

func (u *Uninstall) workspaceEntries() []string {
	return u.folderEntries(u.agentsWorkspace())
}

// folderEntries: f's folders and files, sorted; none when it is missing or a link (read through the home's opener).
func (u *Uninstall) folderEntries(f keptFolder) []string {
	dir := f.dir
	if info, err := u.S.FS.Lstat(dir); err != nil || !info.IsDir() {
		return nil
	}
	h, err := sys.OpenHome(f.home, -1, -1)
	if err != nil {
		return nil
	}
	defer h.Close()
	entries, err := h.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// copyWorkspace copies the agents' workspace to dest.
func (u *Uninstall) copyWorkspace(dest string) error {
	return u.copyFolder(u.agentsWorkspace(), dest)
}

// copyFolder copies what f's account controls, so nothing is followed: DEST is a new 0700 directory outside every
// account's home even through a link, in a parent no one else can change; no link is followed, no setuid or setgid bit
// kept.
func (u *Uninstall) copyFolder(f keptFolder, dest string) error {
	entries := u.folderEntries(f)
	if len(entries) == 0 {
		u.info("%s is empty, so there is nothing to copy", f.what)
		return nil
	}
	if !filepath.IsAbs(dest) {
		return fmt.Errorf("--keep-workspace needs an absolute directory, not %s", dest)
	}
	clean := filepath.Clean(dest)
	for _, home := range []struct{ dir, whose string }{
		{u.P.Home, "the service account's home"}, {u.agentsHome, "the home of the agents' account"},
		{u.devHome, "the person's home"},
	} {
		if home.dir != "" && (inside(clean, home.dir) || inside(realAncestor(u.S.FS, clean), realPath(u.S.FS, home.dir))) {
			return fmt.Errorf("%s cannot be copied into %s (%s)", f.what, home.whose, dest)
		}
	}
	if info, err := u.S.FS.Lstat(clean); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s cannot be copied to %s: it is a symbolic link", f.what, dest)
	} else if err == nil {
		return fmt.Errorf("%s exists: give a directory that does not exist yet", dest)
	}
	u.info("copying %d %s to %s", len(entries), f.items, dest)
	if u.Opt.DryRun {
		fmt.Fprintf(u.out(), "would copy: %s/* -> %s\n", f.dir, dest)
		return nil
	}
	untrusted, uid, gid := -1, -1, -1
	if e, ok := sys.LookupPasswd(u.Ctx, u.S.Runner, f.user); ok {
		untrusted, _ = strconv.Atoi(e.UID)
	}
	if !u.Test {
		admin := cmp.Or(u.manifest.Admin.Name, u.S.Getenv("ABOX_ADMIN_USER"))
		e, ok := sys.LookupPasswd(u.Ctx, u.S.Runner, admin)
		if admin == "" || !ok {
			return fmt.Errorf("could not find the admin account %q to give the copy of %s to", admin, f.what)
		}
		uid, _ = strconv.Atoi(e.UID)
		gid, _ = strconv.Atoi(e.GID)
	}
	if err := u.S.FS.EnsureDir(filepath.Dir(clean), 0o755); err != nil {
		return fmt.Errorf("cannot make %s: %w", filepath.Dir(clean), err)
	}
	h, err := sys.OpenHome(f.home, -1, -1)
	if err != nil {
		return err
	}
	defer h.Close()
	skipped, err := h.CopyOut(f.dir, clean, untrusted, uid, gid)
	for _, s := range skipped {
		u.warn("not copied (not a file, a directory or a link): %s", s)
	}
	if err != nil {
		return fmt.Errorf("could not copy %s to %s: %w", f.what, dest, err)
	}
	return nil
}

func inside(path, dir string) bool {
	return dir != "" && (path == dir || strings.HasPrefix(path, dir+"/"))
}

func realPath(files sys.FS, p string) string {
	if r, err := files.Resolve(p); err == nil {
		return r
	}
	return p
}

func realAncestor(files sys.FS, p string) string {
	rest := ""
	for dir := p; ; dir = filepath.Dir(dir) {
		if r, err := files.Resolve(dir); err == nil {
			return filepath.Join(r, rest)
		}
		if dir == "/" || dir == "." {
			return p
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}
