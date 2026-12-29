//go:build !aboxtesthooks

package sys

import (
	"io/fs"
	"testing"
)

// linkFS: the repo host's folder is a link to another folder; each folder holds one provider's socket.
type linkFS struct {
	OSFS
	dirs map[string][]fs.DirEntry
	link map[string]string
}

func (f linkFS) Readlink(path string) (string, error) {
	if t, ok := f.link[path]; ok {
		return t, nil
	}
	return "", fs.ErrInvalid
}

func (f linkFS) ReadDir(path string) ([]fs.DirEntry, error) {
	if e, ok := f.dirs[path]; ok {
		return e, nil
	}
	return nil, fs.ErrNotExist
}

type socketEntry string

func (e socketEntry) Name() string               { return string(e) }
func (e socketEntry) IsDir() bool                { return false }
func (e socketEntry) Type() fs.FileMode          { return fs.ModeSocket }
func (e socketEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrInvalid }

// A release reads the repo host's folder at its own path; a link there is not followed.
func TestAReleaseFollowsNoLinkAtTheRepoHostsFolder(t *testing.T) {
	root := "/r"
	f := linkFS{
		link: map[string]string{root + RepoHostFolder: "/elsewhere"},
		dirs: map[string][]fs.DirEntry{
			root + RepoHostFolder: {socketEntry("github.sock")},
			"/elsewhere":          {socketEntry("other.sock")},
		},
	}
	h, err := RepoHostOf(f, root)
	if err != nil || h.Provider != "github" || h.Socket != root+RepoHostFolder+"/github.sock" {
		t.Fatalf("%+v %v", h, err)
	}
}
