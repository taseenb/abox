package life

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

var credentialName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,99}$`)

// Purge is purge-retained: what a default uninstall kept (retained.json) is listed (the plan), asked once, then removed
// as one step, every path through the uninstall's allow-list and every credential name checked first. It needs nothing
// of the install: it runs after the uninstall.
type Purge struct {
	S         sys.Session
	P         box.Paths
	Test, Dry bool
	// Progress shows the removal as one line (the command's steps); nil: its line is written to the output.
	Progress StepProgress
	// Ask is the one question, after the plan, on a terminal (nil: none).
	Ask func() (bool, error)
}

func (g *Purge) Run() error {
	s, p := g.S, g.P
	data, err := s.FS.ReadFile(p.Retained)
	if err != nil {
		fmt.Fprintf(s.Out, "Nothing to purge: %s does not exist.\n", p.Retained)
		return nil
	}
	// an install over what an uninstall kept adopts it (the cluster's data, the kept credentials) and leaves
	// retained.json in place; purging it then would remove a live box's data and credentials.
	if _, err := s.FS.Lstat(p.Instance); err == nil {
		return fmt.Errorf("a box is installed here (%s), and it uses the data and credentials that an earlier uninstall kept. "+
			"Nothing was removed. Uninstall it first with sudo abox uninstall", p.Instance)
	}
	r, err := box.ReadRetained(data)
	if err != nil {
		return fmt.Errorf("%s is not a valid %s record: %v. Nothing was removed", p.Retained, box.RetainedSchema, err)
	}
	// the plan: each path and credential checked, the refused ones said
	var paths, files []string
	for _, path := range nonEmpty(r.Paths) {
		if !Removable(s, p, g.Test, s.Getenv("ABOX_ADMIN_HOME"), path) {
			fmt.Fprintf(s.Err, "abox: warning: not removing the kept path %s: it is not safe to remove\n", path)
			continue
		}
		paths = append(paths, path)
	}
	for _, path := range nonEmpty(r.ExtensionData) {
		if !ExtensionDataPath(p, path) {
			fmt.Fprintf(s.Err, "abox: warning: not removing the kept extension data %s: it is not safe to remove\n", path)
			continue
		}
		paths = append(paths, path)
	}
	for _, name := range nonEmpty(r.Credentials) {
		if !credentialName.MatchString(name) || strings.Contains(name, "..") {
			fmt.Fprintf(s.Err, "abox: warning: not removing the credential %q: its name is not safe\n", name)
			continue
		}
		files = append(files, filepath.Join(p.Credstore, box.CredentialFile(name)))
	}
	stateDir := Removable(s, p, g.Test, "", p.StateDir)
	fmt.Fprintln(s.Out, "Purge plan: what the uninstall kept")
	for _, path := range paths {
		fmt.Fprintf(s.Out, "  remove  %s\n", path)
	}
	for _, file := range files {
		fmt.Fprintf(s.Out, "  remove  the credential %s\n", file)
	}
	fmt.Fprintf(s.Out, "  remove  %s\n", p.Retained)
	if stateDir {
		fmt.Fprintf(s.Out, "  remove  %s (abox's state: the upgrade snapshots)\n", p.StateDir)
	}
	if g.Dry {
		fmt.Fprintln(s.Out, "Dry run: nothing was removed.")
		return nil
	}
	if g.Ask != nil {
		ok, err := g.Ask()
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("nothing was purged or removed")
		}
	}
	removed := 0
	ok, _ := runStep(g.Progress, s.Out, "Removing what the uninstall kept", func() (bool, string) {
		if err = g.remove(paths, files, stateDir, &removed); err != nil {
			return false, "Removing what the uninstall kept failed"
		}
		return true, fmt.Sprintf("Removed what the uninstall kept · %d path(s)", removed)
	})
	if !ok {
		return err
	}
	fmt.Fprintln(s.Out, "The admin's ~/.abox, the packages abox installed, the accounts and the adopted credentials stay, if the uninstall kept them.")
	return nil
}

// remove removes the plan's paths and credential files, then the record and abox's state directory.
func (g *Purge) remove(paths, files []string, stateDir bool, removed *int) error {
	s, p := g.S, g.P
	for _, path := range paths {
		if err := s.FS.RemoveAll(path); err != nil {
			return err
		}
		*removed++
		if id := extensionDataID(p, path); id != "" {
			engine.PruneDataParents(s.FS, p.Root, id, path)
		}
	}
	for _, file := range files {
		if err := s.FS.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		*removed++
	}
	if info, err := s.FS.Lstat(p.Retained); err == nil && !info.IsDir() { // rm -f: a file, never a directory
		if err := s.FS.Remove(p.Retained); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if info, err := s.FS.Lstat(p.StateDir); stateDir && err == nil && info.IsDir() {
		if err := s.FS.RemoveAll(p.StateDir); err != nil {
			return err
		}
	}
	return nil
}

func nonEmpty(l []string) []string {
	return slices.DeleteFunc(slices.Clone(l), func(s string) bool { return s == "" })
}

// ExtensionDataPath: a clean path under /var/lib/ID or /var/backups/ID, never abox's own state directory.
func ExtensionDataPath(p box.Paths, path string) bool { return extensionDataID(p, path) != "" }

// extensionDataID: the ID of an ExtensionDataPath, "" for any other path.
func extensionDataID(p box.Paths, path string) string {
	if path == "" || filepath.Clean(path) != path || strings.Contains(path, "/../") || strings.HasSuffix(path, "/..") {
		return ""
	}
	rel, ok := strings.CutPrefix(path, p.Root+"/var/")
	if !ok {
		return ""
	}
	top, rest, _ := strings.Cut(rel, "/")
	id, _, _ := strings.Cut(rest, "/")
	if (top != "lib" && top != "backups") || !ext.IsID(id) || id == "abox" {
		return ""
	}
	return id
}
