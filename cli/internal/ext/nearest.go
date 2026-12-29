package ext

import (
	"fmt"
	"strings"
)

func UnknownID(id string, ids []string) error {
	msg := fmt.Sprintf("--ext %s: no such extension. The catalog has %s.", id, strings.Join(ids, ", "))
	if near := Nearest(id, ids); near != "" {
		msg += " Did you mean " + near + "?"
	}
	return fmt.Errorf("%s", msg)
}

func Nearest(id string, ids []string) string {
	best, bestDist := "", 3
	for _, candidate := range ids {
		if d := distance(id, candidate); d < bestDist {
			best, bestDist = candidate, d
		}
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
