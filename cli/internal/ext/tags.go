package ext

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// A version tag is how an outside extension is published (`v1.0.0` or `1.0.0`, a pre-release `v1.1.0-rc.1`): `ext
// update ID` on one moves to the newest tag above it, `ext update --check` names it.

var tagPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)

// TagVersion is tag's version without its v ("" when tag is not a version tag).
func TagVersion(tag string) string {
	if !tagPattern.MatchString(tag) {
		return ""
	}
	return strings.TrimPrefix(tag, "v")
}

// NewerTag is the newest version tag of tags above current (a version tag), or "": a pre-release only when current is
// one.
func NewerTag(current string, tags []string) string {
	cur := tagPattern.FindStringSubmatch(current)
	if cur == nil {
		return ""
	}
	best, bestM := "", cur
	for _, t := range tags {
		m := tagPattern.FindStringSubmatch(t)
		if m == nil || (m[4] != "" && cur[4] == "") || compareTags(m, bestM) <= 0 {
			continue
		}
		best, bestM = t, m
	}
	return best
}

// compareTags: semver precedence of two matches of tagPattern (a release above its pre-releases).
func compareTags(a, b []string) int {
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if c := cmp.Compare(x, y); c != 0 {
			return c
		}
	}
	switch {
	case a[4] == b[4]:
		return 0
	case a[4] == "":
		return 1
	case b[4] == "":
		return -1
	}
	pa, pb := strings.Split(a[4], "."), strings.Split(b[4], ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, xerr := strconv.Atoi(pa[i])
		y, yerr := strconv.Atoi(pb[i])
		var c int
		switch {
		case xerr == nil && yerr == nil:
			c = cmp.Compare(x, y)
		case xerr == nil:
			c = -1
		case yerr == nil:
			c = 1
		default:
			c = strings.Compare(pa[i], pb[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(pa), len(pb))
}
