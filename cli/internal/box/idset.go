package box

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// IDRange is the numeric ids First to Last.
type IDRange struct{ First, Last int }

// SubordinateIDs reads an /etc/subuid or /etc/subgid text: the ranges of an account, which a line names by its name or
// its id, and the first id after every account's ranges.
func SubordinateIDs(text, user, id string) (own []IDRange, end int) {
	for _, line := range strings.Split(text, "\n") {
		parts := strings.Split(strings.TrimSpace(line), ":")
		if len(parts) != 3 {
			continue
		}
		first, err1 := strconv.Atoi(parts[1])
		count, err2 := strconv.Atoi(parts[2])
		if err1 != nil || err2 != nil || first < 0 || count < 1 {
			continue
		}
		if parts[0] == user || id != "" && parts[0] == id {
			own = append(own, IDRange{first, first + count - 1})
		}
		end = max(end, first+count)
	}
	return own, end
}

// IDSet writes ids as an nftables set, sorted and with ranges that touch made one, as nft lists them.
func IDSet(ids []IDRange) string {
	ids = slices.Clone(ids)
	slices.SortFunc(ids, func(a, b IDRange) int { return cmp.Compare(a.First, b.First) })
	var merged []IDRange
	for _, r := range ids {
		if n := len(merged); n > 0 && r.First <= merged[n-1].Last+1 {
			merged[n-1].Last = max(merged[n-1].Last, r.Last)
			continue
		}
		merged = append(merged, r)
	}
	words := make([]string, len(merged))
	for i, r := range merged {
		words[i] = strconv.Itoa(r.First)
		if r.Last > r.First {
			words[i] = fmt.Sprintf("%d-%d", r.First, r.Last)
		}
	}
	return "{ " + strings.Join(words, ", ") + " }"
}
