package exttree

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

var (
	ErrUnread     = errors.New("could not read the stream")
	ErrNothing    = errors.New("nothing was sent")
	ErrPackedSize = errors.New("the stream is larger than its limit")
	ErrPlainSize  = errors.New("it unpacks to more than its limit")
	ErrNotGzip    = errors.New("not a gzip tar archive")
)

// gunzip bounds a gzip stream to packed bytes in and plain bytes out: a gzip bomb costs only those bytes.
func gunzip(in io.Reader, packed, plain int64) ([]byte, error) {
	if in == nil {
		in = bytes.NewReader(nil)
	}
	data, err := io.ReadAll(io.LimitReader(in, packed+1))
	switch {
	case err != nil:
		return nil, ErrUnread
	case int64(len(data)) > packed:
		return nil, ErrPackedSize
	case len(data) == 0:
		return nil, ErrNothing
	}
	var out bytes.Buffer
	zr, gzErr := gzip.NewReader(bytes.NewReader(data))
	if gzErr == nil {
		_, gzErr = io.Copy(&out, io.LimitReader(zr, plain+1))
	}
	if int64(out.Len()) > plain {
		return nil, ErrPlainSize
	}
	if gzErr != nil {
		return nil, ErrNotGzip
	}
	return out.Bytes(), nil
}

// Pack: files in name order, 0644, no owner, no time: a tree packs to the same bytes every time.
func Pack(t Tree) []byte {
	names := make([]string, 0, len(t.Files))
	for name := range t.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		body := t.Files[name]
		_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: int64(len(body)), Format: tar.FormatPAX})
		_, _ = tw.Write(body)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

// FromTar also reads `tar -C DIR -czf - .`; a name leaving the tree, or past the limits, is refused.
func FromTar(in io.Reader) (Tree, error) {
	plain, err := gunzip(in, maxArchive, maxArchive+MaxEntries*1024)
	switch {
	case errors.Is(err, ErrNothing):
		return Tree{}, errors.New("nothing was sent (expected a gzip tar of the extension)")
	case errors.Is(err, ErrPackedSize), errors.Is(err, ErrPlainSize):
		return Tree{}, fmt.Errorf("the extension sent is larger than %d MiB", maxArchive>>20)
	case err != nil:
		return Tree{}, fmt.Errorf("the extension sent: %w", err)
	}
	tr := tar.NewReader(bytes.NewReader(plain))
	b := builder{}
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Tree{}, errors.New("the extension sent is not a readable tar")
		}
		if h.Typeflag == tar.TypeXGlobalHeader || h.Typeflag == tar.TypeXHeader {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "" || name == "." {
			continue // the tree's own folder
		}
		if problem := nameProblem(name); problem != "" {
			return Tree{}, fmt.Errorf("the extension sent: %s", problem)
		}
		if seen[name] {
			return Tree{}, fmt.Errorf("the extension sent two entries named %s", name)
		}
		seen[name] = true
		switch {
		case leftOut(name):
		case h.Typeflag == tar.TypeDir:
			b.dirs++
		case h.Typeflag == tar.TypeSymlink:
			return Tree{}, fmt.Errorf("the extension sent %s, which is a symbolic link. Only plain files are allowed", name)
		case h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA:
			return Tree{}, fmt.Errorf("the extension sent: %s is not a plain file", name)
		case h.Size > MaxFile:
			return Tree{}, fmt.Errorf("the extension sent: %s is larger than %d MiB", name, MaxFile>>20)
		default:
			body, err := io.ReadAll(io.LimitReader(tr, MaxFile+1))
			if err != nil || int64(len(body)) != h.Size {
				return Tree{}, fmt.Errorf("the extension sent: %s cannot be read whole", name)
			}
			if err := b.add(name, body); err != nil {
				return Tree{}, fmt.Errorf("the extension sent: %w", err)
			}
		}
	}
	return b.tree("the extension sent")
}

// Limits bound what Unpack writes.
type Limits struct {
	Packed, Plain int64 // the gzip stream, and what it unpacks to
	Entries       int   // files and folders
	File          int64 // one file
}

// ReleaseLimits: a release tree (the repository's files and dist/'s binaries).
var ReleaseLimits = Limits{Packed: 256 << 20, Plain: 1 << 30, Entries: 10000, File: 128 << 20}

// countReader fails once more than max bytes went through it.
type countReader struct {
	r        io.Reader
	n, max   int64
	tooLarge error
}

func (c *countReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	if c.n += int64(n); c.n > c.max {
		return n, c.tooLarge
	}
	return n, err
}

// Unpack writes a gzip tar into dir, an empty folder: regular files and folders only (a link, device, pipe or a name
// leaving dir is refused), 0755 with any execute bit else 0644, owned by the caller. What it wrote before a refusal
// stays: the caller removes dir.
func Unpack(files sys.FS, in io.Reader, dir string, l Limits) error {
	packed := &countReader{r: in, max: l.Packed, tooLarge: ErrPackedSize}
	zr, err := gzip.NewReader(packed)
	if err != nil {
		if errors.Is(err, ErrPackedSize) {
			return err
		}
		return ErrNotGzip
	}
	plain := &countReader{r: zr, max: l.Plain, tooLarge: ErrPlainSize}
	tr := tar.NewReader(plain)
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		switch {
		case err == io.EOF && packed.n > packed.max:
			return ErrPackedSize // read ahead: the error came with bytes the tar did not need
		case err == io.EOF && plain.n > plain.max:
			return ErrPlainSize
		case err == io.EOF:
			return nil
		case errors.Is(err, ErrPackedSize), errors.Is(err, ErrPlainSize):
			return err
		case err != nil:
			return errors.New("not a readable gzip tar")
		}
		if h.Typeflag == tar.TypeXGlobalHeader || h.Typeflag == tar.TypeXHeader {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "" || name == "." {
			continue // the tree's own folder
		}
		if problem := nameProblem(name); problem != "" {
			return errors.New(problem)
		}
		if seen[name] {
			return fmt.Errorf("two entries named %s", name)
		}
		if seen[name] = true; len(seen) > l.Entries {
			return fmt.Errorf("more than %d files and folders", l.Entries)
		}
		mode := fs.FileMode(0o644)
		if h.Mode&0o111 != 0 {
			mode = 0o755
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := files.EnsureDir(path, 0o755); err != nil {
				return err
			}
			continue
		case tar.TypeReg, tar.TypeRegA:
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("%s is a link: only files and folders", name)
		default:
			return fmt.Errorf("%s is not a file or a folder", name)
		}
		if h.Size > l.File {
			return fmt.Errorf("%s is larger than %d MiB", name, l.File>>20)
		}
		body, err := io.ReadAll(io.LimitReader(tr, l.File+1))
		switch {
		case errors.Is(err, ErrPackedSize), errors.Is(err, ErrPlainSize):
			return err
		case err != nil || int64(len(body)) != h.Size:
			return fmt.Errorf("%s cannot be read whole", name)
		}
		if parent := filepath.Dir(path); parent != filepath.Clean(dir) {
			if err := files.EnsureDir(parent, 0o755); err != nil {
				return err
			}
		}
		if err := files.CreateFile(path, body, mode); err != nil {
			return err
		}
	}
}
