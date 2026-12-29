package ext

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/buildinfo"
)

// The manifest formats this release reads: a manifest's "format" (absent: 1) outside them is refused before the strict
// decode, so a tree written for another release is told as such, never as unknown keys. (Format is an option's.)
const (
	MinFormat = 1
	MaxFormat = 1
)

// The two keys' schema, beside their rules.
func init() {
	schemaRules["format"] = schemaRule{bounds: &[2]int{MinFormat, MaxFormat}}
	schemaRules["abox"] = schemaRule{pattern: aboxPattern}
	schemaText["format"] = "The manifest's format, a whole number (1 when absent). abox reads this key first: a manifest " +
		"written for a format this abox does not read is refused with both named, before any other check."
	schemaText["abox"] = "The abox versions the extension is for: >=X.Y.Z, <X.Y.Z, or both joined by a space or a comma " +
		"(\">=1.2.0 <2.0.0\"). abox ext validate, abox ext add, abox ext update, the upgrade's check and the doctor " +
		"refuse an abox outside it, naming both versions. A development version (1.2.0-dev) counts as its base " +
		"(1.2.0). Give one when the extension uses a key a newer abox added."
}

// FormatNumber: a manifest's "format", a positive whole number.
type FormatNumber int

func (f *FormatNumber) UnmarshalJSON(data []byte) error {
	n, err := strconv.Atoi(string(data))
	if err != nil || n < 1 {
		return fmt.Errorf("a positive whole number (the manifest's format, 1 for this abox), not %s", data)
	}
	*f = FormatNumber(n)
	return nil
}

// AboxRange: a manifest's "abox", the abox versions the extension is for: >=X.Y.Z, <X.Y.Z, or both joined by a space or
// a comma.
type AboxRange string

var (
	boundPart    = `(>=|<)(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)`
	aboxPattern  = regexp.MustCompile(`^` + boundPart + `((, ?| )` + boundPart + `)?$`)
	boundPattern = regexp.MustCompile(boundPart)
)

func (r *AboxRange) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("a string, not %s", data)
	}
	if _, _, err := parseRange(s); err != nil {
		return err
	}
	*r = AboxRange(s)
	return nil
}

// parseRange: the range's lower bound (inclusive) and upper bound (exclusive), each nil when absent.
func parseRange(s string) (low, high *[3]int, err error) {
	if !aboxPattern.MatchString(s) {
		return nil, nil, fmt.Errorf("%q is not a version range. Write >=X.Y.Z, <X.Y.Z, or both (\">=1.2.0 <2.0.0\")", s)
	}
	for _, b := range boundPattern.FindAllStringSubmatch(s, -1) {
		v := &[3]int{}
		for i := range v {
			v[i], _ = strconv.Atoi(b[2+i])
		}
		switch {
		case b[1] == ">=" && low == nil:
			low = v
		case b[1] == "<" && high == nil:
			high = v
		default:
			return nil, nil, fmt.Errorf("%q gives two %s bounds. Write one >=X.Y.Z and one <X.Y.Z", s, b[1])
		}
	}
	if low != nil && high != nil && !less(*low, *high) {
		return nil, nil, fmt.Errorf("%q takes no version: its upper bound is not above its lower one", s)
	}
	return low, high, nil
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// releaseVersion: the version a range and a format refusal compare and name: the build's.
func releaseVersion() string { return buildinfo.Version }

// baseVersion: X.Y.Z of a release's version (a dev version 1.2.0-dev is 1.2.0); false for none (an unstamped dev).
func baseVersion(version string) ([3]int, bool) {
	core, _, _ := strings.Cut(version, "+")
	core, _, _ = strings.Cut(core, "-")
	var v [3]int
	if !versionPattern.MatchString(core) {
		return v, false
	}
	for i, part := range strings.Split(core, ".") {
		v[i], _ = strconv.Atoi(part)
	}
	return v, true
}

// AboxOutside decides whether abox version (the running release, or an upgrade's target) is outside a manifest's
// range: "" when the range takes it, when there is none, or when version has no X.Y.Z (an unstamped build); else the
// refusal, naming both. Every check of the range asks it.
func AboxOutside(r AboxRange, version string) string {
	if r == "" {
		return ""
	}
	v, ok := baseVersion(version)
	low, high, err := parseRange(string(r))
	if !ok || err != nil {
		return ""
	}
	if (low == nil || !less(v, *low)) && (high == nil || less(v, *high)) {
		return ""
	}
	return fmt.Sprintf("abox %q does not include abox %s. Use a version of the extension written for abox %s, or "+
		"an abox version in that range", string(r), version, version)
}

// FormatError: a manifest written for a format this release does not read (Lo to Hi). It is the manifest's only
// problem.
type FormatError struct {
	Format, Lo, Hi int
	Version        string
}

func (e *FormatError) Error() string {
	reads := fmt.Sprintf("this abox (%s) reads manifest formats %d to %d", e.Version, e.Lo, e.Hi)
	if e.Lo == e.Hi {
		reads = fmt.Sprintf("this abox (%s) reads manifest format %d only", e.Version, e.Lo)
	}
	if e.Format > e.Hi {
		return fmt.Sprintf("written for manifest format %d, and %s. Update abox, or use a version of the extension "+
			"written for this abox", e.Format, reads)
	}
	return fmt.Sprintf("written for manifest format %d, and %s. Use a newer version of the extension written for "+
		"this abox", e.Format, reads)
}

// peek: a lenient read of the manifest's id, format and abox range, before the strict decode. Each is empty when absent
// or not of its type (format: not a positive whole number; the decode says so at its position).
func peek(data []byte) (top struct {
	id     string
	format int
	abox   AboxRange
}) {
	var raw struct {
		ID     json.RawMessage `json:"id"`
		Format json.RawMessage `json:"format"`
		Abox   json.RawMessage `json:"abox"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return top
	}
	_ = json.Unmarshal(raw.ID, &top.id)
	if n, err := strconv.Atoi(string(raw.Format)); err == nil && n > 0 {
		top.format = n
	}
	var r string
	if json.Unmarshal(raw.Abox, &r) == nil {
		top.abox = AboxRange(r)
	}
	return top
}

// formatProblem: the refusal for a format outside lo..hi, nil inside it (and for 0: absent or not a number).
func formatProblem(format, lo, hi int, version string) error {
	if format == 0 || (format >= lo && format <= hi) {
		return nil
	}
	return &FormatError{Format: format, Lo: lo, Hi: hi, Version: version}
}
