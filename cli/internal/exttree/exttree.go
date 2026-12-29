// Package exttree reads an extension's tree from a folder, a zip or a tar, and writes one; all yield the same digest.
package exttree

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

type Tree struct {
	Files  map[string][]byte
	Digest string
	Bytes  int64 // the files' content, all together
	// LeftOut: the author's tooling the tree held (ext.AuthorTooling), left out of Files, Digest and Bytes.
	LeftOut LeftOut
}

// LeftOut counts the author's tooling files a tree came with and never ships, and their bytes; Names: each one, sorted,
// the tests' folder once as test/.
type LeftOut struct {
	Files int
	Bytes int64
	Names []string
}

const (
	MaxEntries       = 1000     // files and folders
	MaxBytes   int64 = 16 << 20 // all the files together
	MaxFile    int64 = 4 << 20  // one file
)

// FromDir: a link, a device or a hard-linked file is refused; ReadTree keeps the read inside dir.
func FromDir(ctx context.Context, s sys.Session, dir string) (Tree, error) {
	info, err := s.FS.Stat(dir)
	if err != nil || !info.IsDir() {
		return Tree{}, fmt.Errorf("%s is not a folder", dir)
	}
	skip := dotPath
	if _, err := s.FS.Lstat(filepath.Join(dir, ".git")); err == nil {
		listed, err := gitListed(ctx, s, dir)
		if err != nil {
			return Tree{}, err
		}
		skip = func(name string) bool { return dotPath(name) || !listed[name] }
	}
	return readFolder(s.FS, dir, skip)
}

func readFolder(fsys sys.FS, dir string, skip func(string) bool) (Tree, error) {
	entries, err := fsys.ReadTree(dir, sys.TreeLimits{Entries: MaxEntries, Bytes: MaxBytes, Skip: skip})
	switch {
	case errors.Is(err, sys.ErrTreeLimit):
		return Tree{}, fmt.Errorf("%s: %w", dir, errTooLarge)
	case errors.Is(err, sys.ErrTreeChanged):
		return Tree{}, fmt.Errorf("%s changed while it was read", dir)
	case err != nil:
		return Tree{}, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	b := builder{}
	for _, e := range entries {
		switch {
		case e.Mode.IsDir():
			b.dirs++
		case e.Mode.IsRegular() && e.Link == "":
			if err := b.add(e.Name, e.Data); err != nil {
				return Tree{}, fmt.Errorf("%s: %w", dir, err)
			}
		case e.Mode.IsRegular():
			return Tree{}, fmt.Errorf("%s: %s is a hard link to %s. Only plain files are allowed", dir, e.Name, e.Link)
		case e.Link != "":
			return Tree{}, fmt.Errorf("%s: %s is a symbolic link. Only plain files are allowed", dir, e.Name)
		default:
			return Tree{}, fmt.Errorf("%s: %s is not a plain file", dir, e.Name)
		}
	}
	return b.tree(dir)
}

// gitListed: the folder is named safe because it may be another account's. With fsmonitor off and no fetch allowed
// (sys.GitNoFetch), the listing starts no program that the checkout's configuration names.
func gitListed(ctx context.Context, s sys.Session, dir string) (map[string]bool, error) {
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: "git", Args: []string{"-c", "core.fsmonitor=false", "-c", "safe.directory=" + dir,
		"-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard"}, Env: sys.GitNoFetch, Timeout: sys.TimeoutTool})
	switch {
	case errors.Is(err, sys.ErrNotFound):
		return nil, fmt.Errorf("%s is a git checkout, and git is not installed here. Install git, or copy the files to a folder", dir)
	case err != nil:
		return nil, fmt.Errorf("%s: %w", dir, err)
	case !res.OK():
		msg := strings.TrimSpace(string(res.Stderr))
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("git could not list the files of %s: %s", dir, msg)
	}
	listed := map[string]bool{}
	for _, name := range strings.Split(string(res.Stdout), "\x00") {
		for n := name; n != "" && n != "." && !listed[n]; n = path.Dir(n) {
			listed[n] = true
		}
	}
	return listed, nil
}

var errTooLarge = fmt.Errorf("more than %d files and folders, or %d MiB", MaxEntries, MaxBytes>>20)

// dotPath: a dot-path (.git, .DS_Store) or node_modules (the developer's npm install: the box never runs npm, and a
// hook imports only what the tree holds).
func dotPath(name string) bool { return leftOutPart(path.Base(name)) }

func leftOutPart(part string) bool { return strings.HasPrefix(part, ".") || part == "node_modules" }

type builder struct {
	files   map[string][]byte
	bytes   int64
	dirs    int
	leftOut LeftOut
}

// add checks names as the archives do, so a tree the box reads is one a client may send. The author's tooling is
// counted and left out: every way a tree comes in passes here, so the digest is the same whatever brought it.
func (b *builder) add(name string, data []byte) error {
	if problem := nameProblem(name); problem != "" {
		return errors.New(problem)
	}
	if ext.AuthorTooling(name) {
		b.leftOut.Files++
		b.leftOut.Bytes += int64(len(data))
		if strings.HasPrefix(name, ext.ToolingTestDir+"/") {
			name = ext.ToolingTestDir + "/"
		}
		if i, found := slices.BinarySearch(b.leftOut.Names, name); !found {
			b.leftOut.Names = slices.Insert(b.leftOut.Names, i, name)
		}
		return nil
	}
	if int64(len(data)) > MaxFile {
		return fmt.Errorf("%s is larger than %d MiB", name, MaxFile>>20)
	}
	if b.bytes += int64(len(data)); b.bytes > MaxBytes || len(b.files)+b.dirs >= MaxEntries {
		return errTooLarge
	}
	if b.files == nil {
		b.files = map[string][]byte{}
	}
	b.files[name] = data
	return nil
}

// tree: not empty, no name both file and folder (the box could not write it), a manifest at the top.
func (b *builder) tree(where string) (Tree, error) {
	if len(b.files) == 0 {
		return Tree{}, fmt.Errorf("%s holds no file", where)
	}
	for _, name := range slices.Sorted(maps.Keys(b.files)) {
		for d := path.Dir(name); d != "."; d = path.Dir(d) {
			if _, ok := b.files[d]; ok {
				return Tree{}, fmt.Errorf("%s: %s is a file and a folder", where, d)
			}
		}
	}
	if _, ok := b.files[ext.ManifestFile]; !ok {
		return Tree{}, fmt.Errorf("%s has no %s in its top folder", where, ext.ManifestFile)
	}
	return Tree{Files: b.files, Digest: ext.DigestFiles(b.files), Bytes: b.bytes, LeftOut: b.leftOut}, nil
}
