package ext

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// pngOf: a w × h PNG, its pixels random enough that size grows with the area (no compression to speak of).
func pngOf(t *testing.T, w, h int, noise bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if noise {
		seed := uint32(1)
		for i := range img.Pix {
			seed = seed*1664525 + 1013904223
			img.Pix[i] = byte(seed >> 24)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The web draws an icon from a data URL; what breaks the rule draws none (the kind's icon instead).
func TestAnIconIsDrawnFromADataURL(t *testing.T) {
	if got, want := IconURL(PlaceholderIcon()), "data:image/png;base64,"+base64.StdEncoding.EncodeToString(PlaceholderIcon()); got != want {
		t.Errorf("the placeholder: %.60s…", got)
	}
	for name, data := range map[string][]byte{"128 × 128": pngOf(t, 128, 128, false), "not a PNG": []byte("<svg/>"), "none": nil} {
		if got := IconURL(data); got != "" {
			t.Errorf("%s: %.60s…", name, got)
		}
	}
}

// abox's placeholder meets the rule, and every refusal names the rule.
func TestAnIconIsASquarePNGOf256PixelsAtMost64KiB(t *testing.T) {
	if why := IconProblem("icon.png", PlaceholderIcon()); why != "" {
		t.Fatalf("abox's placeholder: %s", why)
	}
	if w, h, ok := IconSize(PlaceholderIcon()); !ok || w != 256 || h != 256 || len(PlaceholderIcon()) > IconMaxBytes {
		t.Fatalf("abox's placeholder is %d × %d (%v), %d bytes", w, h, ok, len(PlaceholderIcon()))
	}
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"an SVG":            {[]byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>\n"), "icon: i.png is not a PNG; "},
		"a truncated PNG":   {PlaceholderIcon()[:20], "icon: i.png is not a PNG; "},
		"128 × 128":         {pngOf(t, 128, 128, false), "icon: i.png is 128 × 128 pixels; "},
		"256 × 128":         {pngOf(t, 256, 128, false), "icon: i.png is 256 × 128 pixels; "},
		"512 × 512":         {pngOf(t, 512, 512, false), "icon: i.png is 512 × 512 pixels; "},
		"over 64 KiB":       {pngOf(t, 256, 256, true), "icon: i.png is 257 KiB; "},
		"one byte too many": {append(PlaceholderIcon(), make([]byte, IconMaxBytes+1-len(PlaceholderIcon()))...), "icon: i.png is 65 KiB; "},
	} {
		if got := IconProblem("i.png", c.data); got != c.want+IconRule {
			t.Errorf("%s: %q, want %q", name, got, c.want+IconRule)
		}
	}
	// The bytes are the image's chunks only, nothing after its end (a decoder skips both)
	padded := append(PlaceholderIcon(), make([]byte, IconMaxBytes-len(PlaceholderIcon()))...)
	if got, want := IconProblem("i.png", padded), fmt.Sprintf("icon: i.png has %d bytes after its end; ", IconMaxBytes-len(PlaceholderIcon()))+IconRule; got != want {
		t.Errorf("64 KiB with bytes after IEND: %q, want %q", got, want)
	}
}

// chunk: a PNG chunk of type typ holding body, its length first and its CRC last.
func chunk(typ string, body []byte) []byte {
	var c bytes.Buffer
	_ = binary.Write(&c, binary.BigEndian, uint32(len(body)))
	c.WriteString(typ)
	c.Write(body)
	_ = binary.Write(&c, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), body...)))
	return c.Bytes()
}

// pngParts: the signature, then chunks.
func pngParts(chunks ...[]byte) []byte {
	return slices.Concat(append([][]byte{pngSignature}, chunks...)...)
}

// ihdr256: the IHDR of a 256 × 256 image of depth bits a channel, colour type colour, interlaced or not.
func ihdr256(depth, colour byte, interlaced bool) []byte {
	body := []byte{0, 0, 1, 0, 0, 0, 1, 0, depth, colour, 0, 0, 0}
	if interlaced {
		body[12] = 1
	}
	return chunk("IHDR", body)
}

// zlibOf: raw compressed as one zlib stream.
func zlibOf(raw []byte) []byte {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write(raw)
	_ = w.Close()
	return b.Bytes()
}

// withChunk: data with a chunk of type typ inserted after its IHDR, its CRC right unless broken.
func withChunk(data []byte, typ, body string, broken bool) []byte {
	at := len(pngSignature) + 12 + 13 // the signature, then IHDR's length, type, 13 bytes and CRC
	c := chunk(typ, []byte(body))
	if broken {
		c[len(c)-1]++
	}
	return slices.Concat(data[:at], c, data[at:])
}

// beforeEnd: data with chunks inserted before its IEND (its last 12 bytes).
func beforeEnd(data []byte, chunks ...[]byte) []byte {
	return slices.Concat(data[:len(data)-12], slices.Concat(chunks...), data[len(data)-12:])
}

// encoded: img as Go's encoder writes it.
func encoded(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// An icon is walked chunk by chunk: IHDR first, then only the chunks of its image, each with its CRC and the length the
// PNG spec gives it, its data (IDAT) one run that inflates to exactly its pixels, then an empty IEND and nothing after
// it. A text chunk, an unknown one, a profile, bytes in an allowed chunk, an IDAT after the image's own or bytes after
// the end would ride along unseen: the review reads every file but the icon as text, and Go's decoder skips them.
func TestAnIconHoldsOnlyItsImage(t *testing.T) {
	for typ, body := range map[string]string{"gAMA": "\x00\x00\xb1\x8f", "cHRM": strings.Repeat("\x00", 32), "sRGB": "\x00",
		"sBIT": "\x08\x08\x08\x08", "pHYs": "\x00\x00\x0b\x13\x00\x00\x0b\x13\x01", "bKGD": "\x00\xff\x00\xff\x00\xff",
		"PLTE": "\xff\x00\x00"} {
		if why := IconProblem("i.png", withChunk(PlaceholderIcon(), typ, body, false)); why != "" {
			t.Errorf("a %s chunk: %s", typ, why)
		}
	}
	// a palette with transparency (PLTE, tRNS), 1 bit a pixel, 16 bits a channel, interlaced: each its exact pixels
	two := image.NewPaletted(image.Rect(0, 0, 256, 256), color.Palette{color.NRGBA{}, color.NRGBA{R: 255, A: 255}})
	many := image.NewPaletted(image.Rect(0, 0, 256, 256), color.Palette{color.NRGBA{}, color.NRGBA{G: 9, A: 9}, color.White})
	adam7, _ := scanlines(ihdr256(8, 6, true)[8:21])
	for name, data := range map[string][]byte{
		"1 bit a pixel, transparent": encoded(t, two),
		"a palette of three":         encoded(t, many),
		"16 bits a channel":          encoded(t, image.NewNRGBA64(image.Rect(0, 0, 256, 256))),
		"interlaced":                 pngParts(ihdr256(8, 6, true), chunk("IDAT", zlibOf(make([]byte, adam7))), chunk("IEND", nil)),
	} {
		if why := IconProblem("i.png", data); why != "" || IconURL(data) == "" {
			t.Errorf("%s: %q", name, why)
		}
	}
	whole := zlibOf(make([]byte, 256*(1+256*4))) // the placeholder's size: 256 rows of a filter byte and 256 RGBA pixels
	endless := []byte{0, 0, 0, 1, 'I', 'E', 'N', 'D'}
	endless = append(endless, binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE([]byte("IEND")))...)
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"a text chunk":        {withChunk(PlaceholderIcon(), "tEXt", "Comment\x00run me", false), "icon: i.png holds the chunk tEXt, no part of its image: save it again without its metadata; "},
		"a compressed text":   {withChunk(PlaceholderIcon(), "zTXt", "k\x00\x00x", false), "icon: i.png holds the chunk zTXt, no part of its image: save it again without its metadata; "},
		"a time":              {withChunk(PlaceholderIcon(), "tIME", "\x07\xea\x0c\x10\x0c\x00\x00", false), "icon: i.png holds the chunk tIME, no part of its image: save it again without its metadata; "},
		"a colour profile":    {withChunk(PlaceholderIcon(), "iCCP", "icc\x00\x00x", false), "icon: i.png holds the chunk iCCP, no part of its image: save it again without its metadata; "},
		"an unknown chunk":    {withChunk(PlaceholderIcon(), "abCd", "<script>", false), "icon: i.png holds the chunk abCd, no part of its image: save it again without its metadata; "},
		"an unknown critical": {withChunk(PlaceholderIcon(), "ABCD", "<script>", false), "icon: i.png holds the chunk ABCD, no part of its image; "},
		"a type not letters":  {withChunk(PlaceholderIcon(), "a\x00\x01b", "", false), "icon: i.png is not a PNG; "},
		"a wrong CRC":         {withChunk(PlaceholderIcon(), "gAMA", "xxxx", true), "icon: i.png is not a PNG; "},
		"bytes after the end": {append(PlaceholderIcon(), "abc"...), "icon: i.png has 3 bytes after its end; "},
		"no end":              {PlaceholderIcon()[:len(PlaceholderIcon())-12], "icon: i.png is not a PNG; "},
		"two headers":         {withChunk(PlaceholderIcon(), "IHDR", strings.Repeat("x", 13), false), "icon: i.png holds the chunk IHDR, no part of its image; "},
		// Each chunk's length, the data's run and its pixels
		"a long pHYs":        {withChunk(PlaceholderIcon(), "pHYs", strings.Repeat("#!/bin/sh\n", 6), false), "icon: i.png holds a pHYs chunk of 60 bytes, which is not its image's; "},
		"a long gAMA":        {withChunk(PlaceholderIcon(), "gAMA", "xxxxx", false), "icon: i.png holds a gAMA chunk of 5 bytes, which is not its image's; "},
		"a palette not RGB":  {withChunk(PlaceholderIcon(), "PLTE", "xxxx", false), "icon: i.png holds a PLTE chunk of 4 bytes, which is not its image's; "},
		"an IEND that holds": {slices.Concat(PlaceholderIcon()[:len(PlaceholderIcon())-12], chunk("IEND", []byte("curl x|sh"))), "icon: i.png is not a PNG; "},
		"an IDAT after the image's": {beforeEnd(PlaceholderIcon(), chunk("IDAT", []byte(strings.Repeat("echo pwned\n", 170)))),
			"icon: i.png holds bytes after its image's data; "},
		"a chunk after the data": {beforeEnd(PlaceholderIcon(), chunk("gAMA", []byte("\x00\x00\xb1\x8f"))), "icon: i.png holds the chunk gAMA after its image's data; "},
		"no data":                {pngParts(ihdr256(8, 6, false), chunk("IEND", nil)), "icon: i.png is not a PNG; "},
		"data not zlib":          {pngParts(ihdr256(8, 6, false), chunk("IDAT", []byte("#!/bin/sh\nrun\n")), chunk("IEND", nil)), "icon: i.png is not a PNG; "},
		"too few pixels":         {pngParts(ihdr256(8, 6, false), chunk("IDAT", zlibOf(make([]byte, 256*(1+256*4)-1))), chunk("IEND", nil)), "icon: i.png is not a PNG; "},
		"too many pixels":        {pngParts(ihdr256(8, 6, false), chunk("IDAT", zlibOf(make([]byte, 256*(1+256*4)+40))), chunk("IEND", nil)), "icon: i.png holds more pixel data than its image; "},
		"bytes after the stream": {pngParts(ihdr256(8, 6, false), chunk("IDAT", append(whole, "rm -rf ~"...)), chunk("IEND", nil)), "icon: i.png holds bytes after its image's data; "},
		"a bad filter byte":      {pngParts(ihdr256(8, 6, false), chunk("IDAT", zlibOf(bytes.Repeat([]byte{9}, 256*(1+256*4)))), chunk("IEND", nil)), "icon: i.png is not a PNG; "},
		// the mutation sampling's survivors: a chunk before the header (one of its length too), a length past the file by
		// less than a chunk
		"a chunk before IHDR":   {slices.Concat(pngSignature, chunk("gAMA", []byte("\x00\x00\xb1\x8f")), PlaceholderIcon()[len(pngSignature):]), "icon: i.png is not a PNG; "},
		"one of IHDR's length":  {slices.Concat(pngSignature, chunk("tEXt", []byte("a\x00header-ish!")), PlaceholderIcon()[len(pngSignature):]), "icon: i.png is not a PNG; "},
		"a length past the end": {slices.Concat(PlaceholderIcon()[:len(PlaceholderIcon())-12], endless), "icon: i.png is not a PNG; "},
	} {
		if got := IconProblem("i.png", c.data); got != c.want+IconRule {
			t.Errorf("%s: %q, want %q", name, got, c.want+IconRule)
		}
		if IconURL(c.data) != "" {
			t.Errorf("%s: the web would draw it", name)
		}
	}
	// each allowed chunk at a length the spec does not give it
	for typ, n := range map[string]int{"gAMA": 5, "cHRM": 31, "sRGB": 2, "sBIT": 5, "pHYs": 8, "bKGD": 3, "tRNS": 257,
		"PLTE": 771} {
		want := fmt.Sprintf("icon: i.png holds a %s chunk of %d bytes, which is not its image's; %s", typ, n, IconRule)
		if got := IconProblem("i.png", withChunk(PlaceholderIcon(), typ, strings.Repeat("x", n), false)); got != want {
			t.Errorf("%s of %d bytes: %q", typ, n, got)
		}
	}
	for _, typ := range []string{"PLTE", "tRNS", "sBIT", "bKGD"} {
		if got := IconProblem("i.png", withChunk(PlaceholderIcon(), typ, "", false)); !strings.Contains(got, "chunk of 0 bytes") {
			t.Errorf("an empty %s: %q", typ, got)
		}
	}
	// abox's own icons pass as they are
	for _, id := range []string{"claude-code", "docker", "github", "hindsight", "mise", "opencode"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", id, "icon.png"))
		if err != nil {
			t.Fatal(err)
		}
		if why := IconProblem(id+"/icon.png", data); why != "" {
			t.Errorf("%s", why)
		}
	}
}

// ext validate, add, update and init's check refuse a tree without an icon or with a bad one, at the icon's key.
func TestAnOutsideTreeNeedsItsIcon(t *testing.T) {
	without := func(f map[string][]byte) {
		f["extension.json"] = []byte(strings.Replace(string(f["extension.json"]), `, "icon": "icon.png"`, "", 1))
		delete(f, "icon.png")
	}
	named := func(icon string) func(map[string][]byte) {
		return func(f map[string][]byte) {
			f["extension.json"] = []byte(strings.Replace(string(f["extension.json"]), `"icon": "icon.png"`, `"icon": "`+icon+`"`, 1))
		}
	}
	for name, c := range map[string]struct {
		change func(map[string][]byte)
		want   string
	}{
		"no icon":            {without, `extension.json:1:1: icon is missing: name a file of the tree ("icon": "icon.png"); ` + IconRule},
		"a path out":         {named("../icon.png"), `extension hello: /x/hello/extension.json:1:74: icon: "../icon.png" must be a path inside the extension's folder; ` + IconRule},
		"a file not there":   {named("art/icon.png"), "extension hello: /x/hello/extension.json:1:74: icon: art/icon.png is missing; " + IconRule},
		"an author's file":   {named("tsconfig.json"), "icon: tsconfig.json is the author's tooling, which never ships to the box"},
		"not a PNG":          {func(f map[string][]byte) { f["icon.png"] = []byte("not a picture\n") }, "icon: icon.png is not a PNG; " + IconRule},
		"the wrong size":     {func(f map[string][]byte) { f["icon.png"] = pngOf(t, 64, 64, false) }, "icon: icon.png is 64 × 64 pixels; " + IconRule},
		"an empty icon name": {named(""), `extension.json:1:74: icon is missing`},
		// A .png file, which no files[] entry installs (the consent would show its target only)
		"not a .png": {func(f map[string][]byte) { named("icon.img")(f); f["icon.img"] = f["icon.png"]; delete(f, "icon.png") },
			"icon: icon.img is not a .png file; " + IconRule},
		"installed too": {func(f map[string][]byte) {
			f["extension.json"] = []byte(strings.Replace(string(f["extension.json"]), `"icon": "icon.png",`,
				`"icon": "icon.png", "files": [{"source": "icon.png", "target": "/opt/abox/tools/hello/icon.png", "mode": "0644"}],`, 1))
		}, "icon: icon.png is the source of files[0] too, which the consent shows by its target only: an icon is never installed; " + IconRule},
		// A source spelled otherwise, a skill's folder
		"installed by another name": {func(f map[string][]byte) {
			f["extension.json"] = []byte(strings.Replace(string(f["extension.json"]), `"icon": "icon.png",`,
				`"icon": "icon.png", "files": [{"source": "./icon.png", "target": "/opt/abox/tools/hello/icon.png", "mode": "0644"}],`, 1))
		}, "icon: icon.png is the source of files[0] too, which the consent shows by its target only: an icon is never installed; " + IconRule},
		"in a skill's folder": {func(f map[string][]byte) {
			named("skills/x/icon.png")(f)
			f["skills/x/SKILL.md"] = []byte("---\nname: x\ndescription: d\n---\n\nx\n")
			f["skills/x/icon.png"] = f["icon.png"]
			delete(f, "icon.png")
		}, "icon: skills/x/icon.png is in skills/, whose folders are installed with their skills: an icon is never installed; " + IconRule},
	} {
		t.Run(name, func(t *testing.T) {
			files := outsideHello()
			c.change(files)
			v := ValidateOutside(FilesReader("/x/hello", files), "/x/hello", nil)
			if v.OK || !slices.ContainsFunc(v.Problems, func(p string) bool { return strings.Contains(p, c.want) }) {
				t.Fatalf("want %q in %q", c.want, v.Problems)
			}
		})
	}
}

// abox's own extension has its icon: the catalog refuses one without.
func TestAboxsOwnExtensionNeedsItsIcon(t *testing.T) {
	files := map[string][]byte{"hello/extension.json": []byte(`{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d"}`)}
	if _, problems := Load(FilesReader("/cat", files), "/cat", OriginAbox); !slices.ContainsFunc(problems, func(p string) bool {
		return strings.HasSuffix(p, "icon is missing: name a file of the tree (\"icon\": \"icon.png\"); "+IconRule)
	}) {
		t.Errorf("%q", problems)
	}
}

// The icon is the tree's one file that is not text: another PNG is refused, the icon is no note.
func TestTheIconIsTheTreesOneFileThatIsNotText(t *testing.T) {
	files := outsideHello()
	files["art/other.png"] = PlaceholderIcon()
	_, problems := loadOutside(t, files)
	if !slices.Equal(problems, []string{"extension hello: art/other.png is not text (UTF-8 with no NUL): an extension's tree is " +
		"text only but its icon (a binary it needs is a files[] download with its url and sha256)"}) {
		t.Errorf("%q", problems)
	}
	root := filepath.Join(t.TempDir(), "hello")
	if v := ValidateOutside(FilesReader(root, outsideHello()), root, nil); !v.OK || slices.ContainsFunc(v.Notes, func(n string) bool {
		return strings.Contains(n, "icon.png")
	}) {
		t.Errorf("%+v", v)
	}
}

// The inflated size of an image is its scanlines, a filter byte and its pixels' bits rounded up to bytes, by Adam7's
// passes when interlaced; Go's decoder, which refuses too few and too many bytes, draws each at that size.
func TestAnImagesScanlinesAreItsInflatedSize(t *testing.T) {
	for _, c := range []struct {
		w, h          uint32
		depth, colour byte
		interlaced    bool
		want          int64
	}{
		{3, 1, 1, 0, false, 2},                        // 3 bits round up to a byte
		{256, 256, 8, 6, false, 256 * 1025},           // the placeholder's
		{256, 256, 16, 6, false, 256 * 2049},          // 16 bits a channel
		{5, 5, 8, 0, true, 36},                        // seven passes: 2 + 2 + 3 + 4 + 4 + 9 + 12
		{1, 1, 8, 2, true, 4},                         // one pixel: the first pass only
		{7, 3, 2, 3, true, 2 + 2 + 0 + 2 + 2 + 4 + 3}, // a palette of 2 bits: pass 3 has no row
	} {
		body := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, c.w), c.h)
		body = append(body, c.depth, c.colour, 0, 0, 0)
		if c.interlaced {
			body[12] = 1
		}
		got, ok := scanlines(body)
		if !ok || got != c.want {
			t.Errorf("%+v: %d (%v)", c, got, ok)
		}
		chunks := [][]byte{chunk("IHDR", body)}
		if c.colour == 3 {
			chunks = append(chunks, chunk("PLTE", make([]byte, 12)))
		}
		data := pngParts(append(chunks, chunk("IDAT", zlibOf(make([]byte, got))), chunk("IEND", nil))...)
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Errorf("%+v: Go's decoder: %v", c, err)
		}
	}
	for name, body := range map[string][]byte{
		"wider than an icon": {0, 1, 0, 0, 0, 0, 1, 0, 8, 6, 0, 0, 0},
		"no width":           {0, 0, 0, 0, 0, 0, 1, 0, 8, 6, 0, 0, 0},
		"colour type 5":      {0, 0, 1, 0, 0, 0, 1, 0, 8, 5, 0, 0, 0},
		"depth 3":            {0, 0, 1, 0, 0, 0, 1, 0, 3, 0, 0, 0, 0},
		"interlace 2":        {0, 0, 1, 0, 0, 0, 1, 0, 8, 6, 0, 0, 2},
	} {
		if _, ok := scanlines(body); ok {
			t.Errorf("%s: ok", name)
		}
	}
}
