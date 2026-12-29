package ui

import (
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// drawn is a terminal's output as the program writes it; seen is closed once it holds want (the frame is drawn).
type drawn struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	want string
	seen chan struct{}
}

func (d *drawn) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.buf.Write(p)
	if d.seen != nil && strings.Contains(d.buf.String(), d.want) {
		close(d.seen)
		d.seen = nil
	}
	return len(p), nil
}

func (d *drawn) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.buf.String()
}

// typedAfter: a terminal whose keys are typed once its output shows want (a key typed before the first frame would
// never show it), its output in out. The keys end when the test does.
func typedAfter(t *testing.T, want, keys string) (Term, *drawn) {
	r, w := io.Pipe()
	out := &drawn{want: want, seen: make(chan struct{})}
	seen := out.seen
	go func() {
		select {
		case <-seen:
			_, _ = w.Write([]byte(keys))
		case <-t.Context().Done():
		}
	}()
	t.Cleanup(func() { _ = w.Close() })
	return Term{In: r, Out: out, Terminal: true}, out
}

// screenOf is what a terminal shows of raw output: its lines (the trailing empty ones dropped), and the cursor's line
// and column. It knows the moves and erasures the programs write (CR, LF as CR LF, CUU/CUD/CUF/CUB/CHA, ED, EL) and
// skips every other escape.
func screenOf(raw string) (lines []string, row, col int) {
	grid := [][]rune{{}}
	put := func(r rune) {
		for len(grid[row]) < col {
			grid[row] = append(grid[row], ' ')
		}
		if col < len(grid[row]) {
			grid[row][col] = r
		} else {
			grid[row] = append(grid[row], r)
		}
		col++
	}
	rs := []rune(raw)
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; {
		case c == '\r':
			col = 0
		case c == '\n': // as a terminal's output mapping (ONLCR) turns it: CR LF
			row, col = row+1, 0
			for len(grid) <= row {
				grid = append(grid, []rune{})
			}
		case c == 0x1b && i+1 < len(rs) && rs[i+1] == '[':
			j := i + 2
			for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
				j++
			}
			if j >= len(rs) {
				i = j
				continue
			}
			params, final := string(rs[i+2:j]), rs[j]
			i = j
			if strings.ContainsAny(params, "?<>=$") {
				continue // a mode or a query
			}
			n, err := strconv.Atoi(params)
			if err != nil || n == 0 {
				n = 1
			}
			switch final {
			case 'A':
				row = max(row-n, 0)
			case 'B':
				row += n
				for len(grid) <= row {
					grid = append(grid, []rune{})
				}
			case 'C':
				col += n
			case 'D':
				col = max(col-n, 0)
			case 'G':
				col = n - 1
			case 'J': // below (0) or all (2)
				if params == "2" {
					grid, row, col = [][]rune{{}}, 0, 0
					continue
				}
				grid[row] = grid[row][:min(col, len(grid[row]))]
				grid = grid[:row+1]
			case 'K':
				if params == "2" {
					grid[row] = []rune{}
				} else {
					grid[row] = grid[row][:min(col, len(grid[row]))]
				}
			}
		case c == 0x1b && i+1 < len(rs) && rs[i+1] == ']': // OSC, to its BEL or ST
			for i++; i < len(rs) && rs[i] != 0x07 && !(rs[i] == 0x1b && i+1 < len(rs) && rs[i+1] == '\\'); i++ {
			}
		case c == 0x1b:
			i++ // a two-byte escape
		default:
			put(c)
		}
	}
	for _, l := range grid {
		lines = append(lines, strings.TrimRight(string(l), " "))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, row, col
}

// The screen model reads what the renderer writes: a line rewritten, moved over and erased.
func TestScreenOfReadsMovesAndErasures(t *testing.T) {
	lines, row, col := screenOf("one\r\ntwo\r\nthree\r\x1b[2A\x1b[Jx\x1b[31my\x1b[m\x1b]0;t\x07\x1b[3Cz")
	if strings.Join(lines, "|") != "xy   z" || row != 0 || col != 6 {
		t.Errorf("%q %d %d", lines, row, col)
	}
}

// What a choice leaves on a real terminal, the command's next line written after it: chosen, its record on a line of
// its own; cancelled, nothing of the list (the command's "abox: cancelled" takes its place, on a line of its own); a
// form done, its title and every answer.
func TestAChoiceLeavesItsLineEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(bounded(t))
	defer cancel()
	for _, c := range []struct {
		name, keys, next string
		want             []string
	}{
		{"chosen", "\x1b[B\r", "next line\n", []string{"before", "Which extension?  mise", "next line"}},
		{"cancelled", "\x1b", "abox: cancelled\n", []string{"before", "abox: cancelled"}},
	} {
		term, out := typedAfter(t, "esc cancel", c.keys)
		_, _ = out.Write([]byte("before\n"))
		_, _ = Select(ctx, term, "Which extension?", extensions())
		_, _ = out.Write([]byte(c.next))
		if lines, row, col := screenOf(out.String()); strings.Join(lines, "|") != strings.Join(c.want, "|") || row != len(c.want) || col != 0 {
			t.Errorf("%s: %q, the cursor at %d,%d\n%q", c.name, lines, row, col, out.String())
		}
	}
	name, yes := "", false
	term, out := typedAfter(t, "esc cancel", "box1\r\x1b[D\r")
	if err := Form(ctx, term, "A new box", []Field{{Label: "Name", TextInput: &name}, {Label: "Default", Confirm: &yes}}); err != nil {
		t.Fatal(err)
	}
	_, _ = out.Write([]byte("next line\n"))
	if lines, _, _ := screenOf(out.String()); strings.Join(lines, "|") != "A new box|  Name     box1|  Default  yes|next line" {
		t.Errorf("the form's record: %q\n%q", lines, out.String())
	}
}
