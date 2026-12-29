package ops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/journal"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The box's log files for the web, read as root through an os.Root (no link followed, regular files only), masked as
// the journal is. A request's name is never echoed.

func init() {
	register(
		&Op{Name: "logs.list", Root: true, Timeout: 30 * time.Second, Decode: strict[NoArgs], Run: typed(logsList)},
		&Op{Name: "logs.read", Root: true, Timeout: 30 * time.Second, AnswerMax: logReadMax, Decode: strict[LogReadArgs],
			Run: typed(logsRead)},
	)
}

const (
	// logListMax is how many files logs.list names, the newest (a busy box has some 350 after a month).
	logListMax                   = 200
	logReadBytes                 = 1 << 20
	logReadBlock                 = 64 << 10
	logLinesDefault, logLinesMax = 500, 2000
	// logReadMax: 1 MiB of text that JSON writes at most twice as long, plus each line's quotes and comma and a
	// [MASKED] longer than the value it hides.
	logReadMax = 4 << 20
)

const (
	LogInstall = "install"
	LogUpgrade = "upgrade"
	LogDoctor  = "doctor"
	LogAudit   = "audit"
	LogOther   = "other"
)

// LatestLinks are the links in the log folder to the last install or upgrade log and to the last doctor log.
var LatestLinks = []string{"latest.log", "latest-doctor.log"}

type LogFile struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Size   int64  `json:"size"`
	Time   string `json:"time"`
	Latest bool   `json:"latest,omitempty"`
}

type LogList struct {
	Dir   string    `json:"dir"`
	Files []LogFile `json:"files"`
	Total int       `json:"total"`
}

type LogReadArgs struct {
	Name  string `json:"name"`
	Lines int    `json:"lines"`
}

type LogRead struct {
	LogFile
	Lines []string `json:"lines"`
	More  bool     `json:"more"`
}

func logKind(name string) string {
	switch {
	case name == "admin.jsonl":
		return LogAudit
	case strings.HasPrefix(name, "install-") && strings.HasSuffix(name, ".log"):
		return LogInstall
	case strings.HasPrefix(name, "upgrade-") && strings.HasSuffix(name, ".log"):
		return LogUpgrade
	case strings.HasPrefix(name, "doctor-") && strings.HasSuffix(name, ".log"):
		return LogDoctor
	}
	return LogOther
}

func logsList(_ context.Context, d Deps, _ NoArgs) (*LogList, error) {
	return listLogs(d)
}

func listLogs(d Deps) (*LogList, error) {
	dir := d.P.LogDir
	out := &LogList{Dir: dir, Files: []LogFile{}}
	entries, err := d.S.FS.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	latest := map[string]bool{}
	var files []LogFile
	var times []time.Time
	for _, e := range entries {
		name := e.Name()
		info, err := d.S.FS.Lstat(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			if slices.Contains(LatestLinks, name) {
				if target, err := d.S.FS.Readlink(filepath.Join(dir, name)); err == nil && (!filepath.IsAbs(target) || filepath.Dir(target) == dir) &&
					!strings.Contains(strings.TrimPrefix(target, dir+"/"), "/") {
					latest[filepath.Base(target)] = true
				}
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		files = append(files, LogFile{Name: name, Kind: logKind(name), Size: info.Size(), Time: info.ModTime().UTC().Format(time.RFC3339)})
		times = append(times, info.ModTime())
	}
	order := make([]int, len(files))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if c := times[b].Compare(times[a]); c != 0 {
			return c
		}
		return strings.Compare(files[a].Name, files[b].Name)
	})
	out.Total = len(files)
	for _, i := range order[:min(len(order), logListMax)] {
		f := files[i]
		f.Latest = latest[f.Name]
		out.Files = append(out.Files, f)
	}
	return out, nil
}

func logsRead(_ context.Context, d Deps, a LogReadArgs) (*LogRead, error) {
	// a name that could name something outside the folder is refused before anything is looked up
	if a.Name == "" || a.Name == "." || a.Name == ".." || strings.ContainsAny(a.Name, "/\\\x00") || !utf8.ValidString(a.Name) {
		return nil, BadRequest("name is a file logs.list names")
	}
	lines := a.Lines
	if lines == 0 {
		lines = logLinesDefault
	}
	if lines < 1 || lines > logLinesMax {
		return nil, BadRequest("lines must be 1 to %d", logLinesMax)
	}
	list, err := listLogs(d)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list.Files, func(f LogFile) bool { return f.Name == a.Name })
	if i < 0 {
		return nil, Refused("no such file among the box's newest %d log files. logs.list lists them", logListMax)
	}
	f := list.Files[i]
	data, more, err := readLogTail(list.Dir, f.Name, lines)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: "cannot read the log file: " + errWords(err), Err: err}
	}
	text := mask.Text(string(data))
	all := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		all = nil
	}
	if len(all) > lines {
		all, more = all[len(all)-lines:], true
	}
	out := &LogRead{LogFile: f, Lines: make([]string, 0, len(all)), More: more}
	for _, l := range all {
		out.Lines = append(out.Lines, journal.Cut(render.Clean(strings.TrimSuffix(l, "\r")), journal.MaxMessage))
	}
	return out, nil
}

func readLogTail(dir, name string, lines int) ([]byte, bool, error) {
	h, err := sys.OpenHome(dir, -1, -1)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = h.Close() }()
	path := filepath.Join(dir, name)
	info, err := h.Lstat(path)
	if err != nil {
		return nil, false, err
	}
	read, newlines := int64(0), 0
	data, err := h.ReadRegularTail(path, logReadBlock, logReadBytes, func(b []byte) bool {
		read += int64(len(b))
		newlines += strings.Count(string(b), "\n")
		return read >= logReadBytes || newlines > lines
	})
	if err != nil {
		return nil, false, err
	}
	return data, int64(len(data)) < info.Size(), nil
}

func errWords(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
