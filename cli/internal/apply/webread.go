package apply

import (
	"errors"
	"fmt"
	"io/fs"
	"path"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// WebReadModes opens agentd's files the web account reads to the group, through an os.Root of the service account's
// home (agentd gives its files that mode; this gives it to one that lacks it).
func (b *Box) WebReadModes() (int, error) {
	if _, err := b.S.FS.Lstat(b.P.Home); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	home, err := sys.OpenHome(b.P.Home, -1, -1)
	if err != nil {
		return 0, err
	}
	defer func() { _ = home.Close() }()
	state := box.WebReadDirs(b.P)[0]
	files := []string{path.Join(state, "status.json"), path.Join(state, "runs.jsonl")}
	trails := path.Join(state, "trails")
	entries, _ := home.ReadDir(trails)
	for _, e := range entries {
		if e.Type().IsRegular() && box.WebTrailFile(e.Name()) {
			files = append(files, path.Join(trails, e.Name()))
		}
	}
	changed := 0
	for _, file := range files {
		info, err := home.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o040 != 0 {
			continue
		}
		if err := home.Chmod(file, box.WebReadFileMode); err != nil {
			return changed, fmt.Errorf("could not open %s to the web account: %w", file, err)
		}
		changed++
	}
	return changed, nil
}

// WebReadLimit bounds one walk's findings; each doctor --fix resumes where the last stopped.
const WebReadLimit = 10000

var WebWalkLimit = 500000

type WebReads struct {
	Paths []string
	Cut   bool
}

// WebOverReads walks the service account's home as the web group reaches it (searchable directories, never a link),
// listing what group or other can read unless agentd shares it (box.WebShares) or it is an ownership-manifest directory.
func (b *Box) WebOverReads() (WebReads, error) {
	home, err := b.webHome()
	if home == nil || err != nil {
		return WebReads{}, err
	}
	defer func() { _ = home.Close() }()
	return b.webWalk(home), nil
}

func (b *Box) WebTighten() (int, bool, error) {
	home, err := b.webHome()
	if home == nil || err != nil {
		return 0, false, err
	}
	defer func() { _ = home.Close() }()
	reads := b.webWalk(home)
	changed := 0
	for _, p := range reads.Paths {
		info, err := home.Lstat(p)
		if err != nil {
			continue
		}
		mode := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if err := home.Chmod(p, mode&^0o066); err != nil {
			return changed, reads.Cut, fmt.Errorf("could not take the web account's access to %s away: %w", p, err)
		}
		changed++
	}
	return changed, reads.Cut, nil
}

func (b *Box) webHome() (*sys.Home, error) {
	if _, err := b.S.FS.Lstat(b.P.Home); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return sys.OpenHome(b.P.Home, -1, -1)
}

func (b *Box) webWalk(home *sys.Home) WebReads {
	var found WebReads
	if info, err := home.Lstat(b.P.Home); err != nil || !info.IsDir() || info.Mode().Perm()&0o011 == 0 {
		return found // a home the group cannot search: nothing in it is reached
	}
	rows := map[string]bool{}
	for _, row := range box.OwnedRows(b.P, true, "root") {
		rows[row.Path] = true
	}
	seen := 0
	for queue := []string{b.P.Home}; len(queue) > 0; queue = queue[1:] {
		entries, err := home.ReadDir(queue[0])
		if err != nil {
			continue
		}
		for _, e := range entries {
			if seen == WebWalkLimit || len(found.Paths) == WebReadLimit {
				found.Cut = true
				return found
			}
			seen++
			p := path.Join(queue[0], e.Name())
			info, err := e.Info()
			if err != nil || !(info.Mode().IsRegular() || info.IsDir()) {
				continue // a link (never followed), a socket, a pipe
			}
			perm := info.Mode().Perm()
			if perm&0o044 != 0 && !box.WebShares(b.P, p) && !(info.IsDir() && rows[p]) {
				found.Paths = append(found.Paths, p)
			}
			if info.IsDir() && perm&0o011 != 0 {
				queue = append(queue, p)
			}
		}
	}
	return found
}
