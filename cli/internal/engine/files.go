package engine

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (e *Extensions) checkFolders(m *ext.Manifest, before ext.Installed, update bool) ([]string, error) {
	if m.Origin != ext.OriginOutside {
		return nil, nil
	}
	present := ext.PresentFolders(e.S.FS.Lstat, e.P.Root, m.ID)
	var r *ext.Installed
	if update {
		r = &before
	} else if k, ok := e.KeptRecords()[m.ID]; ok {
		r = &k
	}
	if problems := ext.FolderProblems(m.ID, present, ext.FoldersOwned(m.ID, r, present, e.unitText)); problems != nil {
		return nil, fmt.Errorf("extension %s: %s", m.ID, strings.Join(problems, "; "))
	}
	folders := []string{}
	if r != nil {
		folders = append(folders, r.Folders()...)
	}
	for _, f := range present {
		folders = ext.Add(folders, f)
	}
	return folders, nil
}

func (e *Extensions) recordFolders(id string) error {
	present := ext.PresentFolders(e.S.FS.Lstat, e.P.Root, id)
	return e.update(id, func(inst *ext.Installed) {
		inst.Journal.AddNames(present, e.genOf(id, inst.Journal), ext.FolderKind)
	})
}

// file writes or downloads f, its entry already journaled.
func (e *Extensions) file(m *ext.Manifest, f ext.File, vars placeholders) error {
	if f.Source == "" && f.Content == nil {
		t, path, err := e.resolve(f.Target)
		if err != nil {
			return err
		}
		if t.Root == "~" {
			return fmt.Errorf("%s: a download belongs to root, so it cannot go under the agents' home", f.Target)
		}
		return e.download(f, path)
	}
	data, err := m.FileData(f, e.S.FS.ReadFile)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", f.Source, err)
	}
	if f.Render {
		text, err := vars.render(string(data))
		if err != nil {
			at := f.Source
			if at == "" {
				at = f.Target
			}
			return fmt.Errorf("%s: %w", at, err)
		}
		data = []byte(text)
	}
	mode, _ := ext.ParseMode(f.Mode)
	t, path, err := e.resolve(f.Target)
	if err != nil {
		return err
	}
	if t.Root == "~" {
		home, err := e.B.AgentsHome()
		if err != nil {
			return err
		}
		defer func() { _ = home.Close() }()
		if err := home.EnsureDir(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if old, err := home.ReadRegularLimit(path, 1<<20); err != nil || !bytes.Equal(old, data) {
			if err := home.WriteFile(path, data, mode); err != nil {
				return err
			}
		}
	} else {
		if err := e.RootDirs(filepath.Dir(path)); err != nil {
			return err
		}
		if old, err := e.S.FS.ReadFile(path); err != nil || !bytes.Equal(old, data) {
			if err := e.B.WriteRoot(path, data, mode); err != nil {
				return err
			}
		}
	}
	return nil
}

// RootDirs refuses a link on the way (only root could have made one; refusing is the safe direction).
func (e *Extensions) RootDirs(dir string) error {
	var missing []string
	for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
		info, err := e.S.FS.Lstat(d)
		if err == nil {
			if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("refusing to write under %s: not a directory (a link?)", d)
			}
			break
		}
		missing = append(missing, d)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := e.B.EnsureRootDir(missing[i], 0o755); err != nil {
			return err
		}
	}
	return nil
}

// credential seals an unsealed generated credential, its entry already journaled.
func (e *Extensions) credential(name string, c ext.Credential) error {
	if c.Generate == "hex32" && !e.B.Store.Has(name) {
		// never a new value for data made with the old one (a kept database): the admin supplies it
		if c.UnlessData != "" {
			held, err := e.holdsData(c.UnlessData)
			if err != nil {
				return err
			}
			if held {
				return fmt.Errorf("%s is not sealed, but %s holds data made with it. Run sudo abox auth set %s --secret-file FILE", name, c.UnlessData, name)
			}
		}
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return err
		}
		value := secret.FromString(hex.EncodeToString(buf))
		secret.Wipe(buf)
		if err := e.B.Store.Seal(name, value); err != nil {
			return err
		}
	}
	return nil
}

// CredentialOwner is the installed extension declaring credential name (abox auth set NAME seals it); else an error.
func CredentialOwner(files sys.FS, p box.Paths, name string) (string, error) {
	owners, err := CredentialOwners(files, p)
	if err != nil {
		return "", err
	}
	if id, ok := owners[name]; ok {
		return id, nil
	}
	return "", fmt.Errorf("%s is not a credential of an installed extension. Run abox ext list to see the installed extensions", name)
}

// CredentialOwners maps each installed extension's declared credential to its id.
func CredentialOwners(files sys.FS, p box.Paths) (map[string]string, error) {
	declared, err := CredentialManifests(files, p)
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	for name, m := range declared {
		owners[name] = m.ID
	}
	return owners, nil
}

// CredentialManifests maps each installed extension's declared credential to that extension's recorded manifest.
func CredentialManifests(files sys.FS, p box.Paths) (map[string]*ext.Manifest, error) {
	state := ext.State{}
	if data, err := files.ReadFile(p.Instance); err == nil {
		in, err := box.ReadInstance(data)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", p.Instance, err)
		}
		if state, err = ext.StateOf(in); err != nil {
			return nil, err
		}
	}
	out := map[string]*ext.Manifest{}
	for _, id := range state.IDs() {
		if m := ext.RecordedOr(state[id], nil); m != nil {
			for name := range m.Credentials {
				if _, taken := out[name]; !taken {
					out[name] = m
				}
			}
		}
	}
	return out, nil
}

// holdsData: the path (a credential's unless_data) exists and is non-empty; a link counts as data (the safe direction).
func (e *Extensions) holdsData(path string) (bool, error) {
	full := e.P.Root + path
	info, err := e.S.FS.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case info.IsDir():
		entries, err := e.S.FS.ReadDir(full)
		if err != nil {
			return false, err
		}
		return len(entries) > 0, nil
	case info.Mode().IsRegular():
		return info.Size() > 0, nil
	}
	return true, nil
}

// readCredential reads a sealed credential's ciphertext.
func (e *Extensions) readCredential(path string) ([]byte, error) {
	if !strings.HasPrefix(path, e.P.Credstore+"/") {
		return nil, fmt.Errorf("%s is not in the credential store %s", path, e.P.Credstore)
	}
	return e.S.FS.ReadFile(path)
}
