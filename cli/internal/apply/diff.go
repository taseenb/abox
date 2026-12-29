package apply

import (
	"fmt"
	"strings"
)

// UnifiedDiff is `diff -u`: three lines of context, GNU diff's hunks (a count of 1 left out; an empty side numbered
// from the line before it).
func UnifiedDiff(from, to string, a, b []string) []string {
	ops := editScript(a, b)
	if len(ops) == 0 {
		return nil
	}
	const context = 3
	out := []string{"--- " + from, "+++ " + to}
	i := 0
	for i < len(ops) {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		start := i - context
		if start < 0 {
			start = 0
		}
		end := i
		for {
			for end < len(ops) && ops[end].kind != ' ' {
				end++
			}
			next := end
			for next < len(ops) && ops[next].kind == ' ' {
				next++
			}
			if next < len(ops) && next-end <= 2*context {
				end = next
				continue
			}
			break
		}
		stop := end + context
		if stop > len(ops) {
			stop = len(ops)
		}
		var aStart, aCount, bStart, bCount int
		aStart, bStart = ops[start].a, ops[start].b
		var body []string
		for _, op := range ops[start:stop] {
			switch op.kind {
			case ' ':
				aCount++
				bCount++
			case '-':
				aCount++
			case '+':
				bCount++
			}
			body = append(body, string(op.kind)+op.text)
		}
		out = append(out, fmt.Sprintf("@@ -%s +%s @@", hunkRange(aStart, aCount), hunkRange(bStart, bCount)))
		out = append(out, body...)
		i = stop
	}
	return out
}

func hunkRange(start, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", start)
	case 1:
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, count)
}

type editOp struct {
	kind byte // ' ', '-', '+'
	text string
	a, b int // a, b int
}

func editScript(a, b []string) []editOp {
	n, m := len(a), len(b)
	if strings.Join(a, "\n") == strings.Join(b, "\n") && n == m {
		return nil
	}
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var ops []editOp
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, editOp{' ', a[i], i, j})
			i++
			j++
		case i < n && (j >= m || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, editOp{'-', a[i], i, j})
			i++
		default:
			ops = append(ops, editOp{'+', b[j], i, j})
			j++
		}
	}
	return ops
}
