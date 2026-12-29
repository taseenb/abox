package ext

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image/png"
	"io"
	"path/filepath"
	"strings"
)

// An extension's icon: a PNG in its tree, square, exactly 256 × 256 pixels, at most 64 KiB, transparency allowed. One
// size draws sharp wherever the web UI shows it (24 to 64 pixels, on 2× and 3× screens), and it is small enough to
// carry in an answer. It is the tree's one file that is not text (reviewTree), so it holds its image alone: a .png
// file of the image's chunks, nothing after its end, which no files[] entry installs.

const (
	IconSide     = 256
	IconMaxBytes = 64 << 10
	// IconRule: every refusal of an icon ends with it.
	IconRule = "an extension's icon is a .png file of exactly 256 × 256 pixels (square), at most 64 KiB, holding its image alone"
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// IconSize reads a PNG's header only: its width and height, ok false when data is not a PNG.
func IconSize(data []byte) (w, h int, ok bool) {
	if !bytes.HasPrefix(data, pngSignature) {
		return 0, 0, false
	}
	c, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, false
	}
	return c.Width, c.Height, true
}

// IconProblem: why data, the file rel, is not an extension's icon ("" when it is), naming the rule.
func IconProblem(rel string, data []byte) string {
	switch w, h, ok := IconSize(data); {
	case len(data) > IconMaxBytes:
		return fmt.Sprintf("icon: %s is %d KiB; %s", rel, (len(data)+1023)>>10, IconRule)
	case !ok:
		return fmt.Sprintf("icon: %s is not a PNG; %s", rel, IconRule)
	case w != IconSide || h != IconSide:
		return fmt.Sprintf("icon: %s is %d × %d pixels; %s", rel, w, h, IconRule)
	default:
		if why := chunkProblem(data); why != "" {
			return fmt.Sprintf("icon: %s %s; %s", rel, why, IconRule)
		}
	}
	return ""
}

// imageChunks: the chunks an icon may hold between its IHDR and its IEND, its image's own, each with the lengths the
// PNG spec gives it: no text, no colour profile, no chunk a decoder skips. The review never reads
// the icon as text, so nothing may ride along in it, in a chunk of its own or in one of these.
var imageChunks = map[string]func(n int) bool{
	"PLTE": func(n int) bool { return n > 0 && n <= 768 && n%3 == 0 },
	"tRNS": func(n int) bool { return n > 0 && n <= 256 },
	"IDAT": func(int) bool { return true },
	"gAMA": func(n int) bool { return n == 4 },
	"cHRM": func(n int) bool { return n == 32 },
	"sRGB": func(n int) bool { return n == 1 },
	"sBIT": func(n int) bool { return n >= 1 && n <= 4 },
	"pHYs": func(n int) bool { return n == 9 },
	"bKGD": func(n int) bool { return n == 1 || n == 2 || n == 6 },
}

const notAPNG = "is not a PNG"

// metadata: the words of a chunk no image needs (the editors' text, time and profile), with what to do about it.
const metadata = "save it again without its metadata"

// chunkProblem walks data's chunks after the signature: IHDR first (13 bytes), then only imageChunks, each whole with
// its CRC and its length, the IDATs one run (at least one), then IEND (empty) and nothing after it; the IDATs' data
// must inflate to exactly the image the IHDR names (pixelsProblem). Why not, else "". Go's decoder alone would skip an
// unknown chunk, an IDAT after the image's last, bytes after its stream and bytes after the end.
func chunkProblem(data []byte) string {
	rest, ihdr := data[len(pngSignature):], []byte(nil)
	var idat []byte
	begun := false // the IDATs' run
	for prev := ""; ; {
		if len(rest) < 12 {
			return notAPNG
		}
		n := binary.BigEndian.Uint32(rest)
		if uint64(n) > uint64(len(rest)-12) {
			return notAPNG
		}
		typ, end := string(rest[4:8]), 8+int(n)
		if !chunkType(typ) || crc32.ChecksumIEEE(rest[4:end]) != binary.BigEndian.Uint32(rest[end:]) {
			return notAPNG
		}
		body := rest[8:end]
		rest = rest[end+4:]
		switch fits := imageChunks[typ]; {
		case prev == "" && (typ != "IHDR" || n != 13):
			return notAPNG
		case prev == "":
			ihdr = body
		case typ == "IEND" && (n != 0 || !begun):
			return notAPNG
		case typ == "IEND" && len(rest) > 0:
			return fmt.Sprintf("has %d bytes after its end", len(rest))
		case typ == "IEND":
			return pixelsProblem(ihdr, idat, data)
		case fits == nil && typ[0] >= 'a': // ancillary: an editor's text, time or profile
			return fmt.Sprintf("holds the chunk %s, no part of its image: %s", typ, metadata)
		case fits == nil:
			return fmt.Sprintf("holds the chunk %s, no part of its image", typ)
		case !fits(int(n)):
			return fmt.Sprintf("holds a %s chunk of %d bytes, which is not its image's", typ, n)
		case typ == "IDAT":
			begun, idat = true, append(idat, body...)
		case begun: // the IDATs are one run, and only IEND follows it
			return fmt.Sprintf("holds the chunk %s after its image's data", typ)
		}
		prev = typ
	}
}

// pixelsProblem: why the IDATs' joined data, idat, is not exactly the image ihdr names, else "": the zlib stream
// inflates to the header's scanlines (each a filter byte, then its pixels; Adam7's seven passes when interlaced), ends
// with its checksum at the data's end, and Go's decoder draws the whole file.
func pixelsProblem(ihdr, idat, data []byte) string {
	want, ok := scanlines(ihdr)
	if !ok {
		return notAPNG
	}
	in := bytes.NewReader(idat) // an io.ByteReader: flate reads no byte past the stream's end
	z, err := zlib.NewReader(in)
	if err != nil {
		return notAPNG
	}
	got, err := io.Copy(io.Discard, io.LimitReader(z, want+1))
	switch {
	case err != nil || got < want:
		return notAPNG
	case got > want:
		return "holds more pixel data than its image"
	}
	if _, err := z.Read(make([]byte, 1)); err != io.EOF || in.Len() > 0 {
		return "holds bytes after its image's data"
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return notAPNG
	}
	return ""
}

// adam7: an interlaced image's seven passes, each its first pixel and its step.
var adam7 = [7]struct{ x, y, dx, dy int64 }{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2},
	{0, 1, 1, 2}}

// scanlines: the inflated size of the image ihdr names (width, height, bit depth, colour type, interlace), ok false
// for a header no PNG has.
func scanlines(ihdr []byte) (int64, bool) {
	w, h := int64(binary.BigEndian.Uint32(ihdr)), int64(binary.BigEndian.Uint32(ihdr[4:]))
	depth, colour, interlace := int64(ihdr[8]), ihdr[9], ihdr[12]
	channels := map[byte]int64{0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[colour]
	if channels == 0 || depth == 0 || 16%depth != 0 || w == 0 || h == 0 || w > IconSide || h > IconSide || interlace > 1 {
		return 0, false
	}
	size := func(w, h int64) int64 {
		if w == 0 || h == 0 {
			return 0
		}
		return h * (1 + (w*channels*depth+7)/8)
	}
	if interlace == 0 {
		return size(w, h), true
	}
	var total int64
	for _, p := range adam7 {
		total += size((w-p.x+p.dx-1)/p.dx, (h-p.y+p.dy-1)/p.dy)
	}
	return total, true
}

// chunkType: four ASCII letters, as a PNG's chunk types are.
func chunkType(typ string) bool {
	for _, c := range []byte(typ) {
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

// IconURL: data as the web draws it, a data URL (data:image/png;base64,…); "" when data breaks the rule.
func IconURL(data []byte) string {
	if IconProblem("", data) != "" {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}

// checkIcon: the manifest names an icon, and it meets the rule.
func (m *Manifest) checkIcon(r Reader, label string, has Payload) []string {
	p := problems{prefix: cmp.Or(m.ID, label)}
	switch {
	case m.Icon == "":
		p.add("%s", iconMissing)
	case !cleanRelative(m.Icon):
		p.add("icon: %q must be a path inside the extension's folder; %s", m.Icon, IconRule)
	case !has(m.Icon):
		p.add("icon: %s %s; %s", m.Icon, missingWords(m.Icon), IconRule)
	case !strings.HasSuffix(m.Icon, ".png"):
		p.add("icon: %s is not a .png file; %s", m.Icon, IconRule)
	case m.installsIcon() >= 0:
		p.add("icon: %s is the source of files[%d] too, which the consent shows by its target only: an icon is never installed; %s",
			m.Icon, m.installsIcon(), IconRule)
	case strings.HasPrefix(m.Icon, "skills/"): // a skill's folder installs whole
		p.add("icon: %s is in skills/, whose folders are installed with their skills: an icon is never installed; %s",
			m.Icon, IconRule)
	default:
		data, err := r.ReadFile(filepath.Join(m.Dir, filepath.FromSlash(m.Icon)))
		if err != nil {
			p.add("icon: cannot read %s: %v", m.Icon, err)
		} else if why := IconProblem(m.Icon, data); why != "" {
			p.add("%s", why)
		}
	}
	return p.list
}

// installsIcon: the index of the files[] entry whose source is the icon, -1 when none is.
func (m *Manifest) installsIcon() int {
	for i, f := range m.Files {
		if f.Source != "" && filepath.Clean(f.Source) == filepath.Clean(m.Icon) {
			return i
		}
	}
	return -1
}

const iconMissing = `icon is missing: name a file of the tree ("icon": "icon.png"); ` + IconRule
