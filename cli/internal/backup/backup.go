// Package backup writes and reads abox's backup archives: a gzip'd tar whose first entry is manifest.json, then one
// folder per part (abox/…, credentials/, ext/ID/), with a sha256sum line beside it.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	Schema   = "abox/backup@1"
	manifest = "manifest.json"
	Ext      = ".tar.gz"
	// BoxPrefix names a whole-box archive: abox-STAMP.tar.gz.
	BoxPrefix = "abox"
	// KindBox is a whole-box archive, KindExtension one extension's.
	KindBox       = "box"
	KindExtension = "extension"
)

type Manifest struct {
	Schema      string       `json:"schema"`
	Abox        string       `json:"abox"`
	CreatedAt   string       `json:"created_at"`
	Kind        string       `json:"kind"`
	Scheduled   bool         `json:"scheduled,omitempty"`
	Host        Host         `json:"host"`
	Parts       []Part       `json:"parts"`
	LeftOut     []LeftOut    `json:"left_out,omitempty"`
	Credentials []Credential `json:"credentials,omitempty"`
}

type Host struct {
	InstallID string `json:"install_id,omitempty"`
	MachineID string `json:"machine_id,omitempty"`
	KeyMode   string `json:"key_mode,omitempty"`
}

// Part is a top folder of the archive (abox/admin, credentials, ext/ID).
type Part struct {
	Name  string  `json:"name"`
	Bytes int64   `json:"bytes"`
	Ext   *ExtRef `json:"ext,omitempty"`
}

type ExtRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type LeftOut struct {
	Ext string `json:"ext"`
	Why string `json:"why"`
}

type Credential struct {
	Name    string `json:"name"`
	Meaning string `json:"meaning,omitempty"`
}

func (m Manifest) Part(name string) (Part, bool) {
	i := slices.IndexFunc(m.Parts, func(p Part) bool { return p.Name == name })
	if i < 0 {
		return Part{}, false
	}
	return m.Parts[i], true
}

// Name is PREFIX-YYYYmmddTHHMMSSZ.tar.gz, unused in dir (a second one in the same second gets .1, .2…).
func Name(dir, prefix string, t time.Time) string {
	base := prefix + "-" + t.UTC().Format(stampLayout)
	name := base + Ext
	for n := 1; exists(filepath.Join(dir, name)) || exists(filepath.Join(dir, name+".sha256")); n++ {
		name = fmt.Sprintf("%s.%d%s", base, n, Ext)
	}
	return name
}

// Write makes the archive from staging via dest.partial and a rename: dest exists only complete.
func Write(dest, staging string, m Manifest) (err error) {
	m.Schema = Schema
	for i := range m.Parts {
		n, err := size(filepath.Join(staging, filepath.FromSlash(m.Parts[i].Name)))
		if err != nil {
			return err
		}
		m.Parts[i].Bytes = n
	}
	partial := dest + ".partial"
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(partial)
		}
	}()
	sum := sha256.New()
	gz, _ := gzip.NewWriterLevel(io.MultiWriter(f, sum), gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	doc, _ := json.MarshalIndent(m, "", "  ")
	if err := tw.WriteHeader(&tar.Header{Name: manifest, Mode: 0o600, Size: int64(len(doc) + 1), ModTime: time.Now(),
		Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(append(doc, '\n')); err != nil {
		return err
	}
	for _, p := range m.Parts {
		root := filepath.Join(staging, filepath.FromSlash(p.Name))
		if err := addTree(tw, root, p.Name); err != nil {
			return err
		}
		if err := os.RemoveAll(root); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	line := hex.EncodeToString(sum.Sum(nil)) + "  " + filepath.Base(dest) + "\n"
	if err := os.WriteFile(dest+".sha256", []byte(line), 0o600); err != nil {
		return err
	}
	return os.Rename(partial, dest)
}

func size(root string) (int64, error) {
	var n int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() && !d.IsDir() {
			return fmt.Errorf("%s is not a regular file or a folder", p)
		}
		if info, err := d.Info(); err == nil && d.Type().IsRegular() {
			n += info.Size()
		}
		return nil
	})
	return n, err
}

// addTree writes root under name; links and special files were already refused.
func addTree(tw *tar.Writer, root, name string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		entry := path.Join(name, filepath.ToSlash(rel))
		info, err := d.Info()
		if err != nil {
			return err
		}
		h := &tar.Header{Name: entry, Mode: int64(info.Mode().Perm()), ModTime: info.ModTime()}
		if d.IsDir() {
			h.Typeflag, h.Name = tar.TypeDir, entry+"/"
			return tw.WriteHeader(h)
		}
		h.Typeflag, h.Size = tar.TypeReg, info.Size()
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}

type Archive struct {
	Path     string
	Manifest Manifest
}

// Open checks the archive against its .sha256 line and reads its manifest.
func Open(p string) (*Archive, error) {
	line, err := os.ReadFile(p + ".sha256")
	if err != nil {
		return nil, fmt.Errorf("%s has no checksum file %s.sha256: %w", p, p, err)
	}
	want, name, _ := strings.Cut(strings.TrimSpace(string(line)), "  ")
	if name != filepath.Base(p) {
		return nil, fmt.Errorf("%s.sha256 names %q, not %s", p, name, filepath.Base(p))
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return nil, err
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != want {
		return nil, fmt.Errorf("%s does not match its checksum: the archive is damaged", p)
	}
	m, err := Peek(p)
	if err != nil {
		return nil, err
	}
	return &Archive{Path: p, Manifest: m}, nil
}

// Peek reads the archive's manifest without checking its checksum (Open does): for a listing.
func Peek(p string) (Manifest, error) {
	a := &Archive{Path: p}
	err := a.walk(func(h *tar.Header, r io.Reader) (bool, error) {
		if h.Name != manifest {
			return false, fmt.Errorf("%s does not start with %s", p, manifest)
		}
		if err := json.NewDecoder(io.LimitReader(r, manifestMax)).Decode(&a.Manifest); err != nil {
			return false, fmt.Errorf("%s: %s: %w", p, manifest, err)
		}
		return false, nil
	})
	if err != nil {
		return Manifest{}, err
	}
	if a.Manifest.Schema != Schema {
		return Manifest{}, fmt.Errorf("%s is a %q archive, and this release reads only %s archives", p, a.Manifest.Schema, Schema)
	}
	return a.Manifest, nil
}

func (a *Archive) walk(fn func(*tar.Header, io.Reader) (bool, error)) error {
	f, err := os.Open(a.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%s: %w", a.Path, err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", a.Path, err)
		}
		more, err := fn(h, tr)
		if err != nil || !more {
			return err
		}
	}
}

// manifestMax bounds the manifest, which is read into memory.
const manifestMax = 16 << 20

// free is a variable for the tests alone.
var free = Free

// Extract writes the named parts (all when none) under dest as root's: only folders and regular files inside dest, and
// no more than nine tenths of the space that dest's disk has free.
func (a *Archive) Extract(dest string, parts ...string) error {
	room, err := free(dest)
	if err != nil {
		return err
	}
	room -= room / 10
	want := func(name string) bool {
		if len(parts) == 0 {
			return name != manifest
		}
		return slices.ContainsFunc(parts, func(p string) bool { return name == p || strings.HasPrefix(name, p+"/") })
	}
	return a.walk(func(h *tar.Header, r io.Reader) (bool, error) {
		name := strings.TrimSuffix(h.Name, "/")
		if !want(name) {
			return true, nil
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return false, fmt.Errorf("%s: %q leaves the archive's folder", a.Path, h.Name)
		}
		to := filepath.Join(dest, filepath.FromSlash(name))
		mode := fs.FileMode(h.Mode).Perm()
		switch h.Typeflag {
		case tar.TypeDir:
			return true, os.MkdirAll(to, mode|0o700)
		case tar.TypeReg:
			if room -= h.Size; room < 0 {
				return false, fmt.Errorf("%s holds more than the disk of %s has room for", a.Path, dest)
			}
			if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
				return false, err
			}
			f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return false, err
			}
			if _, err := io.Copy(f, r); err != nil {
				f.Close()
				return false, err
			}
			return true, f.Close()
		}
		return false, fmt.Errorf("%s: %q is not a file or a folder", a.Path, h.Name)
	})
}

// Newest is the newest PREFIX-*.tar.gz in dir ("" when none).
func Newest(dir, prefix string) string {
	names := archives(dir, prefix)
	if len(names) == 0 {
		return ""
	}
	return filepath.Join(dir, names[len(names)-1])
}

// ArchivesOf is every archive in dir under any of the prefixes, newest first (NewestFirst); one prefix's before the
// next's at the same time.
func ArchivesOf(dir string, prefixes ...string) []string {
	var out []string
	for _, prefix := range prefixes {
		out = append(out, Archives(dir, prefix)...)
	}
	return NewestFirst(out)
}

// NewestFirst sorts archives of any folder and prefix by the time each was made, then by Name's sequence (a second
// archive in one second after the first). Archives made at the same time keep their order.
func NewestFirst(archives []string) []string {
	made := make(map[string]string, len(archives))
	for _, a := range archives {
		made[a] = madeAt(a)
	}
	slices.SortStableFunc(archives, func(a, b string) int { return strings.Compare(made[b], made[a]) })
	return archives
}

const stampLayout = "20060102T150405Z"

// madeAt is STAMP.SEQUENCE from the archive's name, else its manifest's time (a renamed archive), else the file's.
func madeAt(p string) string {
	made := order(filepath.Base(p))
	made = made[strings.LastIndexByte(made, '-')+1:]
	if stamp, _, _ := strings.Cut(made, "."); isStamp(stamp) {
		return made
	}
	if m, err := Peek(p); err == nil {
		if t, err := time.Parse(time.RFC3339, m.CreatedAt); err == nil {
			return order(t.UTC().Format(stampLayout))
		}
	}
	if info, err := os.Stat(p); err == nil {
		return order(info.ModTime().UTC().Format(stampLayout))
	}
	return ""
}

func isStamp(s string) bool {
	_, err := time.Parse(stampLayout, s)
	return err == nil
}

// Prune deletes every PREFIX-*.tar.gz in dir but keep, with its checksum: the one-archive rule.
func Prune(dir, prefix, keep string) error {
	for _, n := range archives(dir, prefix) {
		if filepath.Join(dir, n) == keep {
			continue
		}
		for _, p := range []string{n, n + ".sha256"} {
			if err := os.Remove(filepath.Join(dir, p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// Staging makes dir/.staging-STAMP (root's, 0700), where a run stages its parts.
func Staging(dir string, t time.Time) (string, error) {
	base := filepath.Join(dir, ".staging-"+t.UTC().Format(stampLayout))
	p := base
	for n := 1; ; n++ {
		err := os.Mkdir(p, 0o700)
		if err == nil || !errors.Is(err, fs.ErrExist) || n > 100 {
			return p, err
		}
		p = fmt.Sprintf("%s.%d", base, n)
	}
}

// Clean removes what a run that died left in dir: staging folders and partial archives.
func Clean(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".staging-") || strings.HasSuffix(e.Name(), Ext+".partial") {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// Archives is dir's PREFIX-*.tar.gz, newest first (paths).
func Archives(dir, prefix string) []string {
	names := archives(dir, prefix)
	out := make([]string, 0, len(names))
	for i := len(names) - 1; i >= 0; i-- {
		out = append(out, filepath.Join(dir, names[i]))
	}
	return out
}

func archives(dir, prefix string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && strings.HasPrefix(n, prefix+"-") && strings.HasSuffix(n, Ext) {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(order(a), order(b)) })
	return out
}

// order sorts PREFIX-STAMP.N.tar.gz (Name's second archive in one second) after PREFIX-STAMP.tar.gz.
func order(name string) string {
	base, seq := strings.TrimSuffix(name, Ext), 0
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		if n, err := strconv.Atoi(base[i+1:]); err == nil {
			base, seq = base[:i], n
		}
	}
	return fmt.Sprintf("%s.%06d", base, seq)
}

// Free is the space left in dir for root, in bytes.
func Free(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
