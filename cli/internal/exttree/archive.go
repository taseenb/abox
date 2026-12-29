package exttree

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"unicode"

	"github.com/taseenb/abox/cli/internal/sys"
)

const maxArchive = MaxBytes + 4<<20

// FromZip reads the extension in a zip. Every entry is checked before anything is read, and each file is read through a
// limit, so a lying header cannot inflate. One top folder (a source archive's `REPO-REF/`) is stepped into; dot-paths
// and __MACOSX/ are left out.
func FromZip(fsys sys.FS, file string) (Tree, error) {
	data, err := fsys.ReadFileLimit(file, maxArchive)
	switch {
	case errors.Is(err, sys.ErrTooLarge):
		return Tree{}, fmt.Errorf("%s is larger than %d MiB", file, maxArchive>>20)
	case err != nil:
		return Tree{}, fmt.Errorf("cannot read %s: %w", file, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Tree{}, fmt.Errorf("%s is not a zip archive", file)
	}
	if len(zr.File) > MaxEntries {
		return Tree{}, fmt.Errorf("%s: %w", file, errTooLarge)
	}
	var declared uint64
	seen := map[string]bool{}
	for _, f := range zr.File {
		if problem := nameProblem(strings.TrimSuffix(f.Name, "/")); problem != "" {
			return Tree{}, fmt.Errorf("%s: %s", file, problem)
		}
		if seen[f.Name] {
			return Tree{}, fmt.Errorf("%s: two entries named %s", file, f.Name)
		}
		seen[f.Name] = true
		mode := f.Mode()
		switch {
		case mode.IsDir(), leftOut(f.Name):
		case mode&fs.ModeSymlink != 0:
			return Tree{}, fmt.Errorf("%s: %s is a symbolic link. Only plain files are allowed", file, f.Name)
		case !mode.IsRegular():
			return Tree{}, fmt.Errorf("%s: %s is not a plain file", file, f.Name)
		case f.UncompressedSize64 > uint64(MaxFile):
			return Tree{}, fmt.Errorf("%s: %s is larger than %d MiB", file, f.Name, MaxFile>>20)
		default:
			if declared += f.UncompressedSize64; declared > uint64(MaxBytes) {
				return Tree{}, fmt.Errorf("%s: %w", file, errTooLarge)
			}
		}
	}
	files := map[string][]byte{}
	dirs := 0
	for _, f := range zr.File {
		if leftOut(f.Name) {
			continue
		}
		if f.Mode().IsDir() {
			dirs++
			continue
		}
		body, err := readZipFile(f)
		if err != nil {
			return Tree{}, fmt.Errorf("%s in %s: %w", f.Name, file, err)
		}
		files[f.Name] = body
	}
	b := builder{dirs: dirs}
	for name, body := range stepIn(files) {
		if err := b.add(name, body); err != nil {
			return Tree{}, fmt.Errorf("%s: %w", file, err)
		}
	}
	return b.tree(file)
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	body, err := io.ReadAll(io.LimitReader(rc, MaxFile+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("it cannot be read: %w", err)
	case int64(len(body)) > MaxFile:
		return nil, fmt.Errorf("it is larger than %d MiB", MaxFile>>20)
	case uint64(len(body)) != f.UncompressedSize64:
		return nil, errors.New("its size does not match its header")
	}
	return body, nil
}

func nameProblem(name string) string {
	switch {
	case name == "":
		return "an entry with no name"
	case strings.ContainsRune(name, '\\'):
		return fmt.Sprintf("a backslash in a name: %q", name)
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return fmt.Sprintf("a control character in a name: %q", name)
	case path.IsAbs(name):
		return fmt.Sprintf("an absolute path: %q", name)
	case name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") || strings.HasSuffix(name, "/.."):
		return fmt.Sprintf("a name that leaves the tree: %q", name)
	case path.Clean(name) != name:
		return fmt.Sprintf("not a clean path: %q", name)
	}
	return ""
}

// leftOut: a dot-path, node_modules, or the macOS Finder's resource forks.
func leftOut(name string) bool {
	for _, part := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if leftOutPart(part) || part == "__MACOSX" {
			return true
		}
	}
	return false
}

func stepIn(files map[string][]byte) map[string][]byte {
	top := ""
	for name := range files {
		first, _, found := strings.Cut(name, "/")
		if !found || (top != "" && first != top) {
			return files
		}
		top = first
	}
	if top == "" {
		return files
	}
	out := make(map[string][]byte, len(files))
	for name, body := range files {
		out[strings.TrimPrefix(name, top+"/")] = body
	}
	return out
}
