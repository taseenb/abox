package skills

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/taseenb/abox/cli/internal/syncstate"
)

// HarnessLinks: the links showing the store to the box's harnesses (their manifests' skills_link), none without.
func (s *Store) HarnessLinks() []string {
	var out []string
	for _, rel := range s.LinkRels {
		out = append(out, filepath.Join(s.Home.Dir, filepath.FromSlash(rel)))
	}
	return out
}

// LinkHarness makes each harness's link root's link to the store's bound path when its folder (the harness's, the
// agents') exists: that folder is never made here; the doctor checks the link. A real folder of skills there (the
// harness's own) is first moved to the skills backups, with a line.
func (s *Store) LinkHarness() error {
	for _, link := range s.HarnessLinks() {
		info, err := s.Home.Lstat(filepath.Dir(link))
		if err != nil || !info.IsDir() {
			continue
		}
		if err := s.keepHarnessSkills(link); err != nil {
			return err
		}
		if err := s.Home.Symlink(s.Mount, link); err != nil {
			return err
		}
	}
	return nil
}

// keepHarnessSkills copies a non-empty real folder at link to Backups/skills-STAMP/harness-skills/ (root's).
func (s *Store) keepHarnessSkills(link string) error {
	info, err := s.Home.Lstat(link)
	if err != nil || !info.IsDir() {
		return nil
	}
	if entries, err := s.Home.ReadDir(link); err != nil || len(entries) == 0 {
		return err
	}
	files, err := readTree(s.Home, link)
	if err != nil {
		return fmt.Errorf("cannot back up %s before linking the skills store: %w", link, err)
	}
	to := filepath.Join(s.Backups, "skills-"+syncstate.Stamp(s.Now()), "harness-skills")
	if err := ensureDirs(s.FS, to); err != nil {
		return err
	}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		dst := filepath.Join(to, filepath.FromSlash(rel))
		if err := ensureDirs(s.FS, filepath.Dir(dst)); err != nil {
			return err
		}
		if err := s.FS.WriteFile(dst, files[rel], 0o600); err != nil {
			return err
		}
	}
	s.info("%s was a folder of skills: moved to %s (the skills store's link replaces it)", link, to)
	return nil
}
