// Package journal reads unit journals with cursors; Follow catches up within Keep lines, else reports a gap.
package journal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

const Harness = "harness"

var Default = []string{Harness, "agentd", "web"}

const helper = "helper"

const (
	// Keep: lines a view keeps; a catch-up finding more is a gap then the last Keep-1, so together they fill a view.
	Keep       = 2000
	MaxMessage = 4096
	// MaskWindow: what a mask reads of a message, so a 1 MiB entry costs at most 16 KiB yet shown secrets end inside.
	MaskWindow      = 16 << 10
	maxIdent        = 256
	maxLine         = 1 << 20
	maxCursor       = 512
	defaultPriority = 6
)

const fields = "MESSAGE,PRIORITY,_PID,_COMM,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,UNIT,OBJECT_SYSTEMD_UNIT"

var ErrBadCursor = errors.New("journal: bad cursor")

type Entry struct {
	Cursor   string `json:"cursor"`
	Time     string `json:"time"`
	Unit     string `json:"unit"`
	Ident    string `json:"ident"`
	PID      int    `json:"pid"`
	Priority int    `json:"priority"`
	Message  string `json:"message"`
}

type Event struct {
	Entry *Entry `json:"entry,omitempty"`
	Gap   bool   `json:"gap,omitempty"`
}

type Query struct {
	// Units: short names (harness: every harness's unit) or a harness's id (that harness's unit alone).
	Units []string
	// Harnesses: the box's harnesses, the default's first (ops.JournalHarnesses). A line of one is named harness on a
	// box that holds one, its id on a box that holds more.
	Harnesses []HarnessUnit
	// Matches replace Units with journalctl's own matches (ExtMatches).
	Matches []string
	Lines   int
	After   string
	// Mask rewrites each message before the cut: a secret across the cut is masked whole, never shown in part.
	Mask func(string) string
}

// leftOut: PID 1's info lines about the helper's instances. Notices, warnings and the instances' own lines are shown.
func leftOut(e Entry) bool {
	return e.Unit == helper && e.PID == 1 && e.Priority >= defaultPriority
}

func shown(sink func(Entry) error) func(Entry) error {
	return func(e Entry) error {
		if leftOut(e) {
			return nil
		}
		return sink(e)
	}
}

var cursorShape = regexp.MustCompile(`^[a-z]=[0-9a-f]+(;[a-z]=[0-9a-f]+)*$`)

func ValidCursor(c string) bool {
	return len(c) <= maxCursor && cursorShape.MatchString(c)
}

// ExtMatches: journalctl matches for extension id's lines, each a unit: its own (abox-ID.service, the manifest's,
// abox-ID@…) and its hooks', ops', export and command checks' (abox-{hook,op,exports,check}-ID_…); never another
// extension's ("@" and "_" are never in an id). userUnits log under _SYSTEMD_USER_UNIT, which -u does not read, and
// journalctl ANDs a field match with every -u: with them every term is a field match, plus their own lines and their
// manager's (pinned to agentsUID), patterns resolved against seen.
func ExtMatches(id string, units, userUnits []string, agentsUID string, seen []string) []string {
	exact := append([]string{"abox-" + id + ".service"}, units...)
	patterns := []string{"abox-" + id + "@*.service", "abox-hook-" + id + "_*", "abox-op-" + id + "_*", "abox-exports-" + id + "_*", "abox-check-" + id + "_*"}
	var names, out []string
	for _, u := range exact {
		if !slices.Contains(names, u) {
			names = append(names, u)
		}
	}
	if len(userUnits) == 0 {
		for _, u := range append(names, patterns...) {
			out = append(out, "-u", u)
		}
		return out
	}
	for _, u := range seen {
		for _, pat := range patterns {
			if ok, _ := path.Match(pat, u); ok && !slices.Contains(names, u) {
				names = append(names, u)
			}
		}
	}
	term := func(words ...string) {
		if len(out) > 0 {
			out = append(out, "+")
		}
		out = append(out, words...)
	}
	for _, u := range names {
		term("_SYSTEMD_UNIT=" + u)
		term("_PID=1", "UNIT="+u)
		term("_UID=0", "OBJECT_SYSTEMD_UNIT="+u)
	}
	for _, u := range userUnits {
		if agentsUID == "" {
			term("_SYSTEMD_USER_UNIT=" + u)
			continue
		}
		term("_UID="+agentsUID, "_SYSTEMD_USER_UNIT="+u)
		term("_UID="+agentsUID, "_COMM=systemd", "USER_UNIT="+u)
	}
	return out
}

func argList(q Query, extra ...string) ([]string, error) {
	if len(q.Matches) > 0 {
		args := append([]string{"-o", "json", "--no-pager", "--all", "--output-fields=" + fields}, q.Matches...)
		return append(args, extra...), nil
	}
	units, err := q.UnitArgs()
	if err != nil {
		return nil, fmt.Errorf("journal: %w", err)
	}
	args := append([]string{"-o", "json", "--no-pager", "--all", "--output-fields=" + fields}, units...)
	return append(args, extra...), nil
}

func Read(ctx context.Context, run sys.Runner, q Query) ([]Entry, error) {
	var out []Entry
	err := Scan(ctx, run, q, func(e Entry) error {
		out = append(out, e)
		return nil
	})
	return out, err
}

func Scan(ctx context.Context, run sys.Runner, q Query, sink func(Entry) error) error {
	if q.After != "" {
		return errors.New("journal: a cursor cannot be used to read the last lines")
	}
	if q.Lines < 0 {
		return errors.New("journal: the number of lines must be 0 or more")
	}
	return scan(ctx, run, q, shown(sink), "-n", strconv.Itoa(q.Lines))
}

// Follow hands sink the journal as written. After a cursor it catches up: entries since, if Keep or fewer; else a gap,
// then the last Keep-1. It then follows after the last entry read, so none is lost or repeated; a left-out entry counts
// for the catch-up and moves the cursor.
func Follow(ctx context.Context, run sys.Runner, q Query, sink func(Event) error) error {
	emit := func(e Entry) error { return sink(Event{Entry: &e}) }
	if q.After == "" {
		if q.Lines < 0 {
			return errors.New("journal: the number of lines must be 0 or more")
		}
		return scan(ctx, run, q, shown(emit), "-f", "-n", strconv.Itoa(q.Lines))
	}
	if !ValidCursor(q.After) {
		return ErrBadCursor
	}
	var caught []Entry
	collect := func(e Entry) error {
		caught = append(caught, e)
		return nil
	}
	if err := scan(ctx, run, q, collect, "--after-cursor="+q.After, "-n", strconv.Itoa(Keep+1)); err != nil {
		return err
	}
	if len(caught) > Keep {
		if err := sink(Event{Gap: true}); err != nil {
			return err
		}
		caught = nil
		if err := scan(ctx, run, q, collect, "-n", strconv.Itoa(Keep-1)); err != nil {
			return err
		}
	}
	last := q.After
	handOn := func(e Entry) error {
		if !leftOut(e) {
			if err := emit(e); err != nil {
				return err
			}
		}
		if e.Cursor != "" {
			last = e.Cursor
		}
		return nil
	}
	for _, e := range caught {
		if err := handOn(e); err != nil {
			return err
		}
	}
	return scan(ctx, run, q, handOn, "--after-cursor="+last, "-f")
}

func scan(ctx context.Context, run sys.Runner, q Query, sink func(Entry) error, extra ...string) error {
	args, err := argList(q, extra...)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var sinkErr error
	w := &lineWriter{mask: q.Mask, name: q.nameOf, emit: func(e Entry) error {
		if err := sink(e); err != nil {
			sinkErr = err
			cancel()
			return err
		}
		return nil
	}}
	res, runErr := run.Run(ctx, sys.Cmd{Name: "journalctl", Args: args, Stdout: w})
	if sinkErr != nil {
		return sinkErr
	}
	if runErr != nil {
		return runErr
	}
	if err := w.close(); err != nil {
		return err
	}
	if res.OK() {
		return nil
	}
	said := strings.TrimSpace(render.Line(string(res.Stderr)))
	if strings.Contains(said, "Failed to seek to cursor") {
		return fmt.Errorf("%w: journalctl cannot seek to it (%s)", ErrBadCursor, said)
	}
	if res.Signal != "" {
		return fmt.Errorf("journalctl ended by a signal (%s): %s", res.Signal, said)
	}
	return fmt.Errorf("journalctl failed (exit %d): %s", res.ExitCode, said)
}

var cursorField = regexp.MustCompile(`"__CURSOR"\s*:\s*"([a-z0-9=;]{1,512})"`)

const cursorWindow = 1024

type lineWriter struct {
	emit   func(Entry) error
	mask   func(string) string
	name   func(svc string) string // Query.nameOf
	line   []byte
	over   bool
	cursor string
	err    error
}

func (w *lineWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			w.add(p)
			break
		}
		w.add(p[:i])
		p = p[i+1:]
		if err := w.end(); err != nil {
			w.err = err
			return 0, err
		}
	}
	return n, nil
}

func (w *lineWriter) add(b []byte) {
	if !w.over && len(w.line)+len(b) <= maxLine {
		w.line = append(w.line, b...)
		return
	}
	buf := append(w.line, b...)
	w.over = true
	if w.cursor == "" {
		if m := cursorField.FindSubmatch(buf); m != nil {
			w.cursor = string(m[1])
		}
	}
	if len(buf) > cursorWindow {
		buf = append([]byte(nil), buf[len(buf)-cursorWindow:]...)
	}
	w.line = buf
}

func (w *lineWriter) end() error {
	line, over, cursor := w.line, w.over, w.cursor
	w.line, w.over, w.cursor = w.line[:0], false, ""
	if over {
		e := Entry{Priority: defaultPriority, Message: "(a journal entry of more than 1 MiB, not shown)"}
		if ValidCursor(cursor) {
			e.Cursor = cursor
		}
		return w.emit(e)
	}
	line = bytes.TrimSuffix(line, []byte("\r"))
	if len(bytes.TrimSpace(line)) == 0 {
		return nil
	}
	return w.emit(decode(line, w.mask, w.name))
}

func (w *lineWriter) close() error {
	if w.err != nil || (len(w.line) == 0 && !w.over) {
		return nil
	}
	return w.end()
}

func decode(line []byte, mask func(string) string, name func(string) string) Entry {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(line, &raw); err != nil {
		return Entry{Priority: defaultPriority, Message: message(string(line), mask)}
	}
	field := func(name string) string {
		v, ok := raw[name]
		if !ok {
			return ""
		}
		return value(v)
	}
	e := Entry{Priority: defaultPriority, Message: message(field("MESSAGE"), mask)}
	if c := field("__CURSOR"); ValidCursor(c) {
		e.Cursor = c
	}
	if us, err := strconv.ParseInt(field("__REALTIME_TIMESTAMP"), 10, 64); err == nil && us > 0 {
		e.Time = time.UnixMicro(us).UTC().Format("2006-01-02T15:04:05.000000Z")
	}
	for _, f := range []string{"_SYSTEMD_UNIT", "UNIT", "OBJECT_SYSTEMD_UNIT"} {
		if u := name(field(f)); u != "" {
			e.Unit = u
			break
		}
	}
	ident := field("SYSLOG_IDENTIFIER")
	if ident == "" {
		ident = field("_COMM")
	}
	if mask != nil {
		ident, _ = window(ident)
		ident = mask(ident)
	}
	e.Ident = Cut(render.Line(ident), maxIdent)
	if pid, err := strconv.Atoi(field("_PID")); err == nil && pid > 0 {
		e.PID = pid
	}
	if p, err := strconv.Atoi(field("PRIORITY")); err == nil && p >= 0 && p <= 7 {
		e.Priority = p
	}
	return e
}

// value: a field's text (journalctl: a string; byte arrays when not UTF-8, repeated fields first; null).
func value(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	var items []json.RawMessage
	if json.Unmarshal(v, &items) != nil || len(items) == 0 {
		return ""
	}
	if first := bytes.TrimSpace(items[0]); len(first) > 0 && (first[0] == '"' || first[0] == '[') {
		return value(items[0])
	}
	var b []byte
	for _, item := range items {
		n, err := strconv.Atoi(string(bytes.TrimSpace(item)))
		if err != nil || n < 0 || n > 255 {
			return ""
		}
		b = append(b, byte(n))
	}
	return string(b)
}

// message: masked when asked (its first MaskWindow bytes), then cleaned for a terminal (the masker sees the line breaks
// CR or line separators make, which cleaning turns into "?"), cut at MaxMessage; a message cut before the mask ends
// with "..." even when the mask shortened it.
func message(s string, mask func(string) string) string {
	if mask == nil {
		return Cut(render.Clean(s), MaxMessage)
	}
	s, cutShort := window(s)
	s = render.Clean(mask(s))
	if cutShort && len(s) <= MaxMessage {
		return s + "…"
	}
	return Cut(s, MaxMessage)
}

func window(s string) (string, bool) {
	if len(s) <= MaskWindow {
		return s, false
	}
	i := MaskWindow
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i], true
}

// Cut: s, cut to max bytes at a rune boundary with "…" added when it is longer.
func Cut(s string, max int) string {
	if len(s) <= max {
		return s
	}
	i := max
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "…"
}
