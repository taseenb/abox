package ext

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// An extension's tree is text only, but its icon (icon.go): what consent shows is what the admin can vet. A needed
// binary is a sha256-pinned files[] download. Unreviewable text (minified, huge) is flagged, not refused.

const (
	ReviewLineLimit = 1000
	ReviewSizeLimit = 256 << 10
)

// AppleDouble: a macOS AppleDouble file (`._NAME`: the metadata that a Mac's tar writes beside each file it copies). The
// catalog's walks skip it, so a release tree copied from a Mac without COPYFILE_DISABLE=1 still installs.
func AppleDouble(name string) bool { return strings.HasPrefix(path.Base(name), "._") }

// IsText: UTF-8 with no NUL.
func IsText(data []byte) bool { return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 }

// Unreviewable: why a text file cannot be reviewed ("" when it can): over 256 KiB, or a line over 1,000 characters.
func Unreviewable(data []byte) string {
	var why []string
	if len(data) > ReviewSizeLimit {
		why = append(why, fmt.Sprintf("over %d KiB", ReviewSizeLimit>>10))
	}
	longest := 0
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		longest = max(longest, utf8.RuneCount(line))
	}
	if longest > ReviewLineLimit {
		why = append(why, "a line of "+thousands(longest)+" characters")
	}
	return strings.Join(why, ", ")
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// reviewTree: a non-text file is a problem, an unreviewable one a note. skip's files were checked where they are read.
func (m *Manifest) reviewTree(r Reader, skip []string) (problems, notes []string) {
	entries, err := r.ReadTree(m.Dir, digestLimits)
	if err != nil {
		return []string{fmt.Sprintf("extension %s: cannot read its tree: %v", m.ID, err)}, nil
	}
	apple := 0
	for _, e := range entries {
		if !e.Mode.IsRegular() {
			continue
		}
		switch {
		case AppleDouble(e.Name):
			apple++
		case m.Icon != "" && e.Name == m.Icon: // the one file that is not text, checked by checkIcon
		case !IsText(e.Data) && slices.Contains(skip, e.Name):
		case !IsText(e.Data):
			problems = append(problems, fmt.Sprintf("extension %s: %s is not text (UTF-8 with no NUL): an extension's tree "+
				"is text only but its icon (a binary it needs is a files[] download with its url and sha256)", m.ID, e.Name))
		case Unreviewable(e.Data) != "":
			notes = append(notes, fmt.Sprintf("%s is hard to review: %s", e.Name, Unreviewable(e.Data)))
		}
	}
	if apple > 0 {
		notes = append(notes, fmt.Sprintf("%d macOS AppleDouble files (._NAME) are skipped: a tar on a Mac writes them. "+
			"COPYFILE_DISABLE=1 tar leaves them out", apple))
	}
	return problems, notes
}

func (m *Manifest) readAsText() []string {
	out := m.Executables()
	if m.Compose != "" {
		out = append(out, m.Compose)
	}
	return out
}
