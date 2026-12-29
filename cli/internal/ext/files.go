package ext

import (
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// FilesReader is a Reader over an in-memory tree: an outside extension's files, checked without rereading disk.
func FilesReader(root string, files map[string][]byte) Reader {
	r := filesReader{root: filepath.Clean(root), files: files, dirs: map[string]bool{".": true}}
	for name := range files {
		for d := path.Dir(name); d != "." && !r.dirs[d]; d = path.Dir(d) {
			r.dirs[d] = true
		}
	}
	return r
}

type filesReader struct {
	root  string
	files map[string][]byte
	dirs  map[string]bool
}

func (r filesReader) rel(p string) string {
	rel, err := filepath.Rel(r.root, filepath.Clean(p))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func notExist(op, p string) error { return &fs.PathError{Op: op, Path: p, Err: fs.ErrNotExist} }

func (r filesReader) ReadFile(p string) ([]byte, error) {
	if data, ok := r.files[r.rel(p)]; ok {
		return data, nil
	}
	return nil, notExist("open", p)
}

func (r filesReader) Lstat(p string) (fs.FileInfo, error) {
	rel := r.rel(p)
	if data, ok := r.files[rel]; ok {
		return fileInfo{name: path.Base(rel), size: int64(len(data)), mode: 0o644}, nil
	}
	if r.dirs[rel] {
		return fileInfo{name: path.Base(rel), mode: fs.ModeDir | 0o755}, nil
	}
	return nil, notExist("lstat", p)
}

func (r filesReader) ReadDir(p string) ([]fs.DirEntry, error) {
	rel := r.rel(p)
	if !r.dirs[rel] {
		return nil, notExist("open", p)
	}
	var out []fs.DirEntry
	for _, name := range r.below(rel) {
		if !strings.Contains(strings.TrimPrefix(name, prefix(rel)), "/") {
			info, _ := r.Lstat(filepath.Join(r.root, filepath.FromSlash(name)))
			out = append(out, fs.FileInfoToDirEntry(info))
		}
	}
	return out, nil
}

func (r filesReader) ReadTree(p string, limits sys.TreeLimits) ([]sys.TreeEntry, error) {
	rel := r.rel(p)
	if !r.dirs[rel] {
		return nil, notExist("open", p)
	}
	var out []sys.TreeEntry
	var bytes int64
	skipped := map[string]bool{}
	for _, name := range r.below(rel) {
		sub := strings.TrimPrefix(name, prefix(rel))
		if skipped[path.Dir(sub)] || (limits.Skip != nil && limits.Skip(sub)) {
			skipped[sub] = true
			continue
		}
		e := sys.TreeEntry{Name: sub, Mode: fs.ModeDir | 0o755}
		if data, ok := r.files[name]; ok {
			e.Mode, e.Size, e.Data = 0o644, int64(len(data)), data
			bytes += e.Size
		}
		out = append(out, e)
		if len(out) > limits.Entries || bytes > limits.Bytes {
			return out, sys.ErrTreeLimit
		}
	}
	return out, nil
}

func (r filesReader) below(rel string) []string {
	var names []string
	for name := range r.files {
		if strings.HasPrefix(name, prefix(rel)) {
			names = append(names, name)
		}
	}
	for name := range r.dirs {
		if name != "." && name != rel && strings.HasPrefix(name, prefix(rel)) {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return lessPath(names[i], names[j]) })
	return names
}

// lessPath orders paths part by part, so a folder comes right before what it holds (a/b before a.c).
func lessPath(a, b string) bool {
	pa, pb := strings.Split(a, "/"), strings.Split(b, "/")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return len(pa) < len(pb)
}

func prefix(rel string) string {
	if rel == "." {
		return ""
	}
	return rel + "/"
}

type fileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (f fileInfo) Name() string       { return f.name }
func (f fileInfo) Size() int64        { return f.size }
func (f fileInfo) Mode() fs.FileMode  { return f.mode }
func (f fileInfo) ModTime() time.Time { return time.Time{} }
func (f fileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fileInfo) Sys() any           { return nil }
