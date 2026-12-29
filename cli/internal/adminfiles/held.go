package adminfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

func LockPath(home, id string) string {
	return filepath.Join(home, ".abox", ".locks", id+".lock")
}

func (f *Flow) lock(home *sys.Home, t Target, own owner, holder *Holder) (*sys.Lock, error) {
	e := f.Env
	path := LockPath(f.Admin.Home, t.LockID)
	for _, dir := range []string{filepath.Dir(filepath.Dir(path)), filepath.Dir(path)} {
		if info, err := home.Lstat(dir); err == nil && !info.IsDir() {
			return nil, fmt.Errorf("%s is not a directory", dir)
		}
		afterCheck(dir)
		if err := home.EnsureDir(dir, 0o700); err != nil {
			return nil, fmt.Errorf("could not make %s: %w", dir, err)
		}
	}
	lock, held, err := home.TryLock(path)
	if err != nil {
		return nil, fmt.Errorf("could not take the lock %s: %w", path, err)
	}
	if !held {
		return nil, &BusyError{Words: fmt.Sprintf("%s is %s", t.Path, holderWords(home, path, holder != nil))}
	}
	if own.ok {
		if err := lock.Chown(own.uid, own.gid); err != nil {
			lock.Release()
			return nil, err
		}
	}
	h := Holder{PID: os.Getpid(), Since: e.Now().UTC().Format("2006-01-02 15:04:05 UTC")}
	if holder != nil {
		h.User, h.Via = holder.User, holder.Via
	} else {
		h.User = e.Getenv("SUDO_USER")
		if h.User == "" {
			h.User = e.Getenv("USER")
		}
		h.SSHClient, _, _ = strings.Cut(e.Getenv("SSH_CLIENT"), " ")
	}
	data, _ := json.Marshal(h)
	if err := lock.Record(append(data, '\n')); err != nil {
		lock.Release()
		return nil, fmt.Errorf("could not write the lock %s: %w", path, err)
	}
	return lock, nil
}

func holderWords(home *sys.Home, path string, op bool) string {
	data, err := home.ReadRegularLimit(path, 4096)
	var h Holder
	if err != nil || json.Unmarshal(data, &h) != nil || h.User == "" {
		return "already being edited by another abox"
	}
	if h.Via == "web" {
		return fmt.Sprintf("being edited in the web UI by %s since %s", h.User, h.Since)
	}
	if op {
		return fmt.Sprintf("being edited in a terminal by %s since %s", h.User, h.Since)
	}
	words := fmt.Sprintf("already being edited by %s since %s (pid %d", h.User, h.Since, h.PID)
	if h.SSHClient != "" {
		words += ", from " + h.SSHClient
	}
	return words + ")"
}

// Held is the admin's file under its lock; every read, write and removal goes through one os.Root of the admin's
// home, so a link the admin's account swaps in after a check is never followed out of the home.
type Held struct {
	f    *Flow
	lock *sys.Lock
	home *sys.Home
}

func (f *Flow) Hold(ctx context.Context, id, path string, holder Holder) (*Held, error) {
	own, err := f.owner(ctx)
	if err != nil {
		return nil, err
	}
	var as *Holder
	if holder != (Holder{}) {
		as = &holder
	}
	uid, gid := -1, -1
	if own.ok {
		uid, gid = own.uid, own.gid
	}
	home, err := sys.OpenHome(f.Admin.Home, uid, gid)
	if err != nil {
		return nil, err
	}
	lock, err := f.lock(home, Target{Path: path, LockID: id}, own, as)
	if err != nil {
		_ = home.Close()
		return nil, err
	}
	return &Held{f: f, lock: lock, home: home}, nil
}

func (h *Held) Release() {
	_ = h.home.Close()
	h.lock.Release()
}

// heldReadLimit bounds a file Keep reads (the admin's config files are small).
const heldReadLimit = 64 << 20

// afterCheck is a test hook: it runs between the link checks and the use of the path.
var afterCheck = func(string) {}

// Keep reads a file of the admin's home through the held root, no link followed; false for a missing file.
func (h *Held) Keep(path string) ([]byte, bool, error) {
	if err := h.noLinkOnTheWay(filepath.Dir(path)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	info, err := h.home.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a plain file, so abox will not read it", path)
	}
	afterCheck(path)
	data, err := h.home.ReadRegularLimit(path, heldReadLimit)
	return data, err == nil, err
}

// Remove removes a file of the admin's home through the held root (a link on the way refused); a missing file is fine.
func (h *Held) Remove(path string) error {
	if err := h.noLinkOnTheWay(filepath.Dir(path)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	afterCheck(path)
	return h.home.Remove(path)
}

// RemoveAll is Remove for a folder and all it holds.
func (h *Held) RemoveAll(path string) error {
	if err := h.noLinkOnTheWay(filepath.Dir(path)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	afterCheck(path)
	return h.home.RemoveAll(path)
}

// Write replaces a file of the admin's home through the held root, making the missing directories from ~/.abox.
func (h *Held) Write(path string, data []byte, mode fs.FileMode) error {
	steps, err := h.f.abox(filepath.Dir(path))
	if err != nil {
		return err
	}
	for _, d := range steps {
		info, err := h.home.Lstat(d)
		switch {
		case err == nil && info.IsDir():
			continue
		case err == nil:
			return fmt.Errorf("%s is not a directory", d)
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("cannot read %s: %w", d, err)
		}
		if err := h.home.EnsureDir(d, 0o700); err != nil {
			return fmt.Errorf("could not make %s: %w", d, err)
		}
		h.f.made = append(h.f.made, d)
	}
	afterCheck(path)
	if err := h.home.WriteFile(path, data, mode); err != nil {
		return fmt.Errorf("could not write %s: %w", path, err)
	}
	return nil
}

// noLinkOnTheWay: each directory from ~/.abox down to dir is a real directory (ErrNotExist for the first missing).
func (h *Held) noLinkOnTheWay(dir string) error {
	steps, err := h.f.abox(dir)
	if err != nil {
		return err
	}
	for _, d := range steps {
		info, err := h.home.Lstat(d)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory, so abox will not follow it", d)
		}
	}
	return nil
}

// abox lists the directories from ~/.abox down to dir; dir must be under ~/.abox.
func (f *Flow) abox(dir string) ([]string, error) {
	top := filepath.Join(f.Admin.Home, ".abox")
	rel, err := filepath.Rel(top, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("%s is not under %s", dir, top)
	}
	steps := []string{top}
	if rel != "." {
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			steps = append(steps, filepath.Join(steps[len(steps)-1], part))
		}
	}
	return steps, nil
}
