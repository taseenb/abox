package apply

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/sys"
)

// ConvergeSkills syncs the store's extension skills with the configured extensions: each skills/NAME/ copied in as
// ext:ID's (rewritten only when different), an unconfigured extension's dropped. The admin's skills are never touched here.
func (b *Box) ConvergeSkills() error {
	if err := b.LinkHarnessSkills(); err != nil {
		return err
	}
	want := b.extensionSkills()
	m, err := readStoreManifest(b.S.FS, b.P)
	if err != nil {
		return err
	}
	owned := false
	for _, r := range m.Skills {
		owned = owned || skills.ExtensionOf(r.Owner) != ""
	}
	if len(want) == 0 && !owned {
		return nil
	}
	s, err := skills.Open(b.S.FS, b.P, b.Agents(), b.Owners, b.now)
	if err != nil {
		return err
	}
	defer s.Close()
	s.Info = b.Info
	wanted := map[string]extSkill{}
	for _, sk := range want {
		wanted[sk.name] = sk
	}
	for name, r := range m.Skills {
		id := skills.ExtensionOf(r.Owner)
		if id == "" {
			continue
		}
		if sk, ok := wanted[name]; !ok || sk.ext != id {
			if err := s.Drop(name); err != nil {
				return err
			}
			b.Info("removed skill %s of extension %s from the skills store", name, id)
		}
	}
	for _, sk := range want {
		read, err := skills.ReadDir(b.S.FS, sk.dir)
		if err != nil {
			return err
		}
		read.Name = sk.name
		r, recorded := m.Skills[sk.name]
		switch {
		case recorded && skills.ExtensionOf(r.Owner) == "":
			return fmt.Errorf("skill %s of extension %s: the skills store already has the admin's skill %s. Run abox skills remove %s first",
				sk.name, sk.ext, sk.name, sk.name)
		case recorded && r.Owner == skills.OwnerOf(sk.ext) && r.Files.Digest() == skills.Hashes(read.Files).Digest() && onDisk(s, sk.name, r):
			continue
		}
		if err := s.Put(read, skills.OwnerOf(sk.ext), "extension "+sk.ext); err != nil {
			return fmt.Errorf("skill %s of extension %s: %w", sk.name, sk.ext, err)
		}
		b.Info("skill %s of extension %s is in the skills store", sk.name, sk.ext)
	}
	return nil
}

func onDisk(s *skills.Store, name string, r skills.Record) bool {
	files, err := s.Read(name)
	return err == nil && skills.Hashes(files).Digest() == r.Files.Digest() && s.Verify(s.Dir+"/"+name) == nil
}

func readStoreManifest(fsys sys.FS, p box.Paths) (skills.Manifest, error) {
	m := skills.Manifest{V: 1, Skills: map[string]skills.Record{}}
	data, err := fsys.ReadFileLimit(skills.ManifestFile(p), 16<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("%s is not a skills store manifest that abox wrote", skills.ManifestFile(p))
	}
	return m, nil
}

// skillClashes: a configured extension's skill named like an admin skill refuses the configuration.
func skillClashes(fsys sys.FS, p box.Paths, cat ext.Catalog, cfg *box.Config) []string {
	if cfg == nil {
		return nil
	}
	m, err := readStoreManifest(fsys, p)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	for _, e := range cfg.Extensions {
		man := cat[e.ID]
		if man == nil {
			continue
		}
		for _, name := range man.Skills {
			if r, ok := m.Skills[name]; ok && skills.ExtensionOf(r.Owner) == "" {
				out = append(out, fmt.Sprintf("extensions.%s: its skill %s has the same name as your skill %s in the skills store. "+
					"Run abox skills remove %s, or keep the extension out", e.ID, name, name, name))
			}
		}
	}
	slices.Sort(out)
	return out
}

// LinkHarnessSkills: for each deployed harness with a skills_link, its folder exists (the agents' own, 0700) and the
// link is root's, pointing at the skills store, skills or not. The doctor's --fix runs it too.
func (b *Box) LinkHarnessSkills() error {
	rels := box.Harnesses().SkillsLinksOf(ReadConfig(b.S.FS, b.P.ConfigDeployed))
	if len(rels) == 0 {
		return nil
	}
	a := b.Agents()
	if info, err := b.S.FS.Lstat(a.Home); err != nil || !info.IsDir() {
		return nil // no agents' home yet: the install makes it, and its apply comes back here
	}
	for _, rel := range rels {
		folder := filepath.Dir(filepath.Join(a.Home, filepath.FromSlash(rel)))
		if _, err := b.S.FS.Lstat(folder); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		home, err := b.agentsHome()
		if err != nil {
			return err
		}
		err = home.EnsureDir(folder, 0o700)
		_ = home.Close()
		if err != nil {
			return fmt.Errorf("could not make %s: %w", folder, err)
		}
	}
	s, err := skills.Open(b.S.FS, b.P, a, b.Owners, b.now)
	if err != nil {
		return err
	}
	defer s.Close()
	s.Info = b.Info
	return s.Link()
}
