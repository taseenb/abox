package remote

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

type Tree struct {
	Version string
	Data    []byte // gzip tar, extracted on the box with `tar -xzf - -C DIR`
	Files   int
	Bytes   int64
	Label   string
	Binary  string
}

// Limits of a tree guard against pointing --source at the wrong directory (a home directory, a disk).
var (
	maxTreeEntries       = 20000
	maxTreeBytes   int64 = 256 << 20
)

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z][0-9A-Za-z.-]*)?$`)

var requiredInTree = []string{"install.sh", "lib/install.sh", "bin/abox", "VERSION"}

// PackSource: in a git checkout the tree is what git sees and the built web UI, never .git, node_modules or other ignored
// output. A symbolic link is refused, and so is any name that could leave the box's unpack directory.
func PackSource(ctx context.Context, s sys.Session, dir string, arch Arch) (Tree, error) {
	info, err := s.FS.Stat(dir)
	if err != nil {
		return Tree{}, fmt.Errorf("--source %s: %w", dir, simpleErr(err))
	}
	if !info.IsDir() {
		return Tree{}, fmt.Errorf("--source %s is not a directory. Give the checkout or the unpacked release", dir)
	}
	for _, need := range requiredInTree {
		fi, err := s.FS.Lstat(filepath.Join(dir, filepath.FromSlash(need)))
		if err != nil || !fi.Mode().IsRegular() {
			return Tree{}, fmt.Errorf("--source %s has no %s. Is it an abox checkout or release?", dir, need)
		}
	}
	if fi, err := s.FS.Lstat(filepath.Join(dir, "web", "dist", "index.html")); err != nil || !fi.Mode().IsRegular() {
		return Tree{}, fmt.Errorf("--source %s has no built web UI. Run bash scripts/build.sh in it first", dir)
	}
	raw, err := s.FS.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return Tree{}, fmt.Errorf("--source %s: cannot read VERSION: %w", dir, simpleErr(err))
	}
	version := strings.TrimSpace(string(raw))
	if !versionPattern.MatchString(version) {
		return Tree{}, fmt.Errorf("--source %s: its VERSION file does not contain a version such as 0.44.0", dir)
	}

	var names []string
	fromGit := false
	if _, err := s.FS.Lstat(filepath.Join(dir, ".git")); err == nil {
		fromGit = true
		names, err = gitFiles(ctx, s, dir)
		if err != nil {
			return Tree{}, err
		}
		names, err = withWebUI(s.FS, dir, names)
		if err != nil {
			return Tree{}, fmt.Errorf("--source %s: %w", dir, err)
		}
	} else {
		names, err = walkFiles(s.FS, dir)
		if err != nil {
			return Tree{}, fmt.Errorf("--source %s: %w", dir, err)
		}
	}
	var extra map[string][]byte
	var binary string
	name := TreeBinary(version, arch)
	carried := false
	for _, n := range names {
		carried = carried || n == name
	}
	if carried {
		abs := filepath.Join(dir, filepath.FromSlash(name))
		fi, err := s.FS.Lstat(abs)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxBinaryBytes {
			return Tree{}, fmt.Errorf("--source %s: %s is not a plain file of a binary's size", dir, name)
		}
		data, err := s.FS.ReadFile(abs)
		if err != nil {
			return Tree{}, fmt.Errorf("--source %s: %w", dir, simpleErr(err))
		}
		if err := CheckBinary(data, arch); err != nil {
			return Tree{}, fmt.Errorf("--source %s: %s: %w", dir, name, err)
		}
		binary = name + " (in the tree)"
	} else {
		data, how, err := boxBinary(ctx, s, dir, version, arch)
		if err != nil {
			return Tree{}, err
		}
		extra = map[string][]byte{name: data}
		binary = how
	}
	tree, err := packFiles(s.FS, dir, names, extra)
	if err != nil {
		return Tree{}, fmt.Errorf("--source %s: %w", dir, err)
	}
	tree.Version = version
	tree.Binary = binary
	tree.Label = dir
	if fromGit {
		tree.Label += " (a git checkout)"
	}
	return tree, nil
}

func simpleErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// gitFiles: fsmonitor off and no fetch, so git starts no program that the checkout's configuration names.
func gitFiles(ctx context.Context, s sys.Session, dir string) ([]string, error) {
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: "git", Args: []string{"-c", "core.fsmonitor=false", "-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard"},
		Env: sys.GitNoFetch, Timeout: sys.TimeoutTool})
	if err != nil {
		if errors.Is(err, sys.ErrNotFound) {
			return nil, fmt.Errorf("--source %s is a git checkout, and git is not installed on this machine. Install git, or give --source an unpacked release", dir)
		}
		return nil, fmt.Errorf("--source %s: %w", dir, err)
	}
	if !res.OK() {
		msg := strings.TrimSpace(string(res.Stderr))
		if msg == "" {
			msg = fmt.Sprintf("git exited %d", res.ExitCode)
		}
		return nil, fmt.Errorf("--source %s: git could not list the files: %s", dir, lastLine(msg))
	}
	seen := map[string]bool{}
	var names []string
	for _, name := range strings.Split(string(res.Stdout), "\x00") {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names, nil
}

// withWebUI adds the built web UI, which git ignores and the box installs.
func withWebUI(fsys sys.FS, dir string, names []string) ([]string, error) {
	built, err := walkFiles(fsys, filepath.Join(dir, "web", "dist"))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, name := range names {
		seen[name] = true
	}
	for _, name := range built {
		if name = "web/dist/" + name; !seen[name] {
			names = append(names, name)
		}
	}
	return names, nil
}

func walkFiles(fsys sys.FS, dir string) ([]string, error) {
	var names []string
	var walk func(abs, rel string) error
	walk = func(abs, rel string) error {
		list, err := fsys.ReadDir(abs)
		if err != nil {
			return err
		}
		for _, e := range list {
			name := path.Join(rel, e.Name())
			switch {
			case e.Name() == ".DS_Store" || e.Name() == ".git":
			case e.IsDir():
				if err := walk(filepath.Join(abs, e.Name()), name); err != nil {
					return err
				}
			default:
				names = append(names, name)
			}
			if len(names) > maxTreeEntries {
				return fmt.Errorf("more than %d files", maxTreeEntries)
			}
		}
		return nil
	}
	return names, walk(dir, "")
}

func packFiles(fsys sys.FS, dir string, names []string, extra map[string][]byte) (Tree, error) {
	names = append([]string(nil), names...)
	for name := range extra {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tree := Tree{}
	checked := map[string]bool{} // directories already seen not to be links
	for _, name := range names {
		if name != path.Clean(name) || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "\x00") {
			return Tree{}, fmt.Errorf("an unusual path in the file list: %q", name)
		}
		if body, ok := extra[name]; ok {
			if tree.Bytes += int64(len(body)); tree.Bytes > maxTreeBytes {
				return Tree{}, fmt.Errorf("more than %d bytes of content", maxTreeBytes)
			}
			if err := addFile(tw, &tree, name, body, 0o755, time.Time{}); err != nil {
				return Tree{}, err
			}
			continue
		}
		if err := noLinkedParents(fsys, dir, name, checked); err != nil {
			return Tree{}, err
		}
		abs := filepath.Join(dir, filepath.FromSlash(name))
		fi, err := fsys.Lstat(abs)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return Tree{}, err
		case fi.Mode()&fs.ModeSymlink != 0:
			return Tree{}, fmt.Errorf("%s is a symbolic link, and only plain files are sent", name)
		case fi.IsDir():
			continue
		case !fi.Mode().IsRegular():
			return Tree{}, fmt.Errorf("not a plain file: %s", name)
		}
		if tree.Files+1 > maxTreeEntries {
			return Tree{}, fmt.Errorf("more than %d files", maxTreeEntries)
		}
		if tree.Bytes+fi.Size() > maxTreeBytes { // from the size, before the file is read into memory
			return Tree{}, fmt.Errorf("more than %d bytes of content", maxTreeBytes)
		}
		body, err := fsys.ReadFile(abs)
		if err != nil {
			return Tree{}, err
		}
		if tree.Bytes += int64(len(body)); tree.Bytes > maxTreeBytes { // a file that grew meanwhile
			return Tree{}, fmt.Errorf("more than %d bytes of content", maxTreeBytes)
		}
		mode := int64(0o644)
		if fi.Mode().Perm()&0o111 != 0 {
			mode = 0o755
		}
		if err := addFile(tw, &tree, name, body, mode, fi.ModTime().Truncate(time.Second)); err != nil {
			return Tree{}, err
		}
	}
	if err := tw.Close(); err != nil {
		return Tree{}, err
	}
	if err := gz.Close(); err != nil {
		return Tree{}, err
	}
	tree.Data = buf.Bytes()
	return tree, nil
}

func addFile(tw *tar.Writer, tree *Tree, name string, body []byte, mode int64, mtime time.Time) error {
	if tree.Files+1 > maxTreeEntries {
		return fmt.Errorf("more than %d files", maxTreeEntries)
	}
	hdr := &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: int64(len(body)), ModTime: mtime}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if _, err := tw.Write(body); err != nil {
		return err
	}
	tree.Files++
	return nil
}

// noLinkedParents refuses a name with a linked parent directory (git can list x/secret.txt while x links outside).
func noLinkedParents(fsys sys.FS, dir, name string, checked map[string]bool) error {
	parts := strings.Split(name, "/")
	prefix := ""
	for _, part := range parts[:len(parts)-1] {
		prefix = path.Join(prefix, part)
		if checked[prefix] {
			continue
		}
		fi, err := fsys.Lstat(filepath.Join(dir, filepath.FromSlash(prefix)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symbolic link, and only plain files are sent", prefix)
		}
		checked[prefix] = true
	}
	return nil
}

func (t Tree) ExtensionIDs() []string {
	zr, err := gzip.NewReader(bytes.NewReader(t.Data))
	if err != nil {
		return nil
	}
	tr := tar.NewReader(zr)
	var ids []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		parts := strings.Split(strings.TrimPrefix(h.Name, "./"), "/")
		if len(parts) == 3 && parts[0] == "extensions" && parts[2] == "extension.json" {
			ids = append(ids, parts[1])
		}
	}
	sort.Strings(ids)
	return ids
}

// File: the tree's file at slash path name, at most 1 MiB; false when none.
func (t Tree) File(name string) ([]byte, bool) {
	zr, err := gzip.NewReader(bytes.NewReader(t.Data))
	if err != nil {
		return nil, false
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, false
		}
		if strings.TrimPrefix(h.Name, "./") == name && h.Typeflag == tar.TypeReg {
			data, err := io.ReadAll(io.LimitReader(tr, 1<<20))
			return data, err == nil
		}
	}
}
