package golden

import (
	"fmt"
	"slices"
	"strings"
)

type step struct {
	op   byte // ' ' in both, '-' only before, '+' only after
	line string
	at   int // its index: before for ' ' and '-', after for '+'
}

// steps is the shortest way from before to after (a longest common subsequence), deletions first.
func steps(before, after []string) []step {
	head := 0
	for head < len(before) && head < len(after) && before[head] == after[head] {
		head++
	}
	tail := 0
	for tail < len(before)-head && tail < len(after)-head && before[len(before)-1-tail] == after[len(after)-1-tail] {
		tail++
	}
	a, b := before[head:len(before)-tail], after[head:len(after)-tail]
	common := make([][]int32, len(a)+1) // of a[i:] and b[j:]
	for i := range common {
		common[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out []step
	for i := range head {
		out = append(out, step{' ', before[i], i})
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, step{' ', a[i], head + i})
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || common[i+1][j] >= common[i][j+1]):
			out = append(out, step{'-', a[i], head + i})
			i++
		default:
			out = append(out, step{'+', b[j], head + j})
			j++
		}
	}
	for i := len(before) - tail; i < len(before); i++ {
		out = append(out, step{' ', before[i], i})
	}
	return out
}

// diff is the script that patch follows: each '-' and ' ' line names the next one like it, so a line that is passed
// over is written only where the place would be unclear without it.
func diff(before, after []string) []string {
	var out []string
	at := 0 // the first line of before that patch has not reached
	var pass func(i int)
	reach := func(i int) { // makes before[i] the next line like it
		if at+slices.Index(before[at:i+1], before[i]) == i {
			return
		}
		if last := i - 1; at+slices.Index(before[at:i], before[last]) == last {
			pass(last)
			return
		}
		same := i - 1
		for before[same] != before[i] {
			same--
		}
		pass(same)
	}
	pass = func(i int) {
		reach(i)
		out = append(out, " "+before[i])
		at = i + 1
	}
	next := 0 // the line of before that the walk is at
	for _, s := range steps(before, after) {
		switch s.op {
		case ' ':
			next = s.at + 1
		case '-':
			reach(s.at)
			out = append(out, "-"+s.line)
			next = s.at + 1
			at = next
		case '+':
			if at < next {
				pass(next - 1)
			}
			out = append(out, "+"+s.line)
		}
	}
	return out
}

func patch(before, script []string) ([]string, error) {
	var out []string
	at := 0
	for _, line := range script {
		if line == "" {
			return nil, fmt.Errorf("an empty line in a change")
		}
		op, text := line[0], line[1:]
		if op == '+' {
			out = append(out, text)
			continue
		}
		i := slices.Index(before[at:], text)
		if i < 0 || (op != '-' && op != ' ') {
			return nil, fmt.Errorf("the base has no line for %q", line)
		}
		out = append(out, before[at:at+i]...)
		if op == ' ' {
			out = append(out, text)
		}
		at += i + 1
	}
	return append(out, before[at:]...), nil
}

// numbered is the changed lines, each run of them after its line number.
func numbered(before, after []string) string {
	var out strings.Builder
	same := true
	for _, s := range steps(before, after) {
		if s.op == ' ' {
			same = true
			continue
		}
		if same {
			fmt.Fprintf(&out, "  line %d\n", s.at+1)
		}
		same = false
		out.WriteString("    " + string(s.op) + s.line + "\n")
	}
	return out.String()
}
