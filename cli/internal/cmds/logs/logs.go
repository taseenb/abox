// Package logs holds `abox logs` (the newest install, upgrade or doctor log) and `abox journal`; both hand the terminal
// to tail or journalctl. `abox journal --json` is its own: one entry or gap per line, with cursors.
package logs

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/journal"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry) {
	reg.Add(logsCommand(), journalCommand())
}

type request struct {
	follow bool
	lines  int
}

func declare(defaultLines int) func(fs *flag.FlagSet, r *request) {
	return func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.follow, "f", false, "keep printing new lines")
		fs.BoolVar(&r.follow, "follow", false, "the same as -f")
		fs.IntVar(&r.lines, "n", defaultLines, "the last `N` lines")
	}
}

// spec: no root on the box (files and journal decide who may read), sudo from the client.
func spec(name, summary string) cli.Spec {
	return cli.Spec{
		Path:      []string{name},
		Summary:   summary,
		Where:     cli.OnBox,
		SudoOnBox: true,
		Remote:    cli.RemotePassthrough,
		NoJSON:    true,
	}
}

func logsCommand() *cli.Command {
	s := spec("logs", "tail the newest install, upgrade or doctor log")
	s.Examples = []string{"sudo abox logs -f"}
	return cli.Define(s, declare(200), func(ctx context.Context, e *cli.Env, r *request, _ []string) (cli.Result, error) {
		if r.lines < 0 {
			return nil, flow.Usagef("-n takes a number of lines, 0 or more")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		target, err := newestLog(e, p.LogDir)
		if err != nil {
			return nil, err
		}
		args := []string{"-n", strconv.Itoa(r.lines)}
		if r.follow {
			args = append(args, "-f")
		}
		return nil, e.Replace("tail", append(args, target))
	})
}

// newestLog is the latest link whose log is newer, else (no link) the folder's newest log.
func newestLog(e *cli.Env, dir string) (string, error) {
	if latest := newestOf(e, dir, ops.LatestLinks); latest != "" {
		return latest, nil
	}
	entries, _ := e.FS.ReadDir(dir)
	var names []string
	for _, entry := range entries {
		if name := entry.Name(); !strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".log") {
			names = append(names, name)
		}
	}
	if newest := newestOf(e, dir, names); newest != "" {
		return newest, nil
	}
	return "", fmt.Errorf("no logs in %s", dir)
}

// newestOf is the path of the newest regular file among names in dir, links followed ("" when none); the first of a tie.
func newestOf(e *cli.Env, dir string, names []string) string {
	var newest string
	var at time.Time
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := e.FS.Stat(path)
		if err == nil && info.Mode().IsRegular() && (newest == "" || info.ModTime().After(at)) {
			newest, at = path, info.ModTime()
		}
	}
	return newest
}

type journalRequest struct {
	follow bool
	lines  lineCount
	json   bool
	after  cursorFlag
	units  string
	ext    string
}

// cursorFlag is --after-cursor, remembering whether it was given: an empty cursor is a mistake, not "no cursor".
type cursorFlag struct {
	c   string
	set bool
}

func (f *cursorFlag) String() string { return f.c }

func (f *cursorFlag) Set(s string) error {
	f.c, f.set = s, true
	return nil
}

type lineCount struct {
	n   int
	set bool
}

func (c *lineCount) String() string { return strconv.Itoa(c.n) }

func (c *lineCount) Set(s string) error {
	n, err := strconv.ParseInt(s, 0, strconv.IntSize)
	if err != nil {
		return err
	}
	c.n, c.set = int(n), true
	return nil
}

func journalCommand() *cli.Command {
	s := spec("journal", "show the journal of abox's units or an extension")
	s.Long = "An extension's lines (--ext) need root on the box."
	s.Examples = []string{"sudo abox journal -f --unit agentd"}
	return cli.Define(s, func(fs *flag.FlagSet, r *journalRequest) {
		fs.BoolVar(&r.follow, "f", false, "keep printing new lines")
		fs.BoolVar(&r.follow, "follow", false, "the same as -f")
		r.lines.n = 100
		fs.Var(&r.lines, "n", "the last `N` lines")
		fs.BoolVar(&r.json, "json", false, "print one JSON object per line")
		fs.Var(&r.after, "after-cursor", "with --json -f: start after `CURSOR`")
		fs.StringVar(&r.units, "unit", defaultUnits, "a comma-separated `LIST` of harness (every one), a harness's ID, agentd, web, secrets-proxy, helper, gateway, session")
		fs.StringVar(&r.ext, "ext", "", "the installed extension `ID`'s lines instead")
	}, func(ctx context.Context, e *cli.Env, r *journalRequest, _ []string) (cli.Result, error) {
		if r.lines.n < 0 {
			return nil, flow.Usagef("-n takes a number of lines, 0 or more")
		}
		// each harness's unit is its manifest's: harness reads them all, a harness's id, alias or service id its own
		var harnesses []journal.HarnessUnit
		if p, err := e.BoxPaths(ctx, false); err == nil {
			harnesses = ops.JournalHarnesses(e.FS, p)
		}
		units, err := journal.ParseUnits(r.units, harnesses)
		if err != nil {
			return nil, flow.Usagef("--unit: %v", err)
		}
		var matches []string
		if r.ext != "" {
			if r.units != defaultUnits {
				return nil, flow.Usagef("--ext and --unit do not go together. Use one of them")
			}
			if matches, err = extMatches(ctx, e, r.ext); err != nil {
				return nil, err
			}
		}
		if r.after.set {
			switch {
			case !r.json || !r.follow:
				return nil, flow.Usagef("--after-cursor goes with --json and -f")
			case r.lines.set:
				return nil, flow.Usagef("--after-cursor and -n do not go together. Use one of them")
			case !journal.ValidCursor(r.after.c):
				return nil, flow.Usagef("--after-cursor takes a journal cursor (s=…;i=…;…), as --json prints them")
			}
		}
		if !r.json {
			return nil, e.Replace("journalctl", textArgs(journal.Query{Units: units, Harnesses: harnesses, Matches: matches}, r))
		}
		return nil, printJSON(ctx, e, journal.Query{Units: units, Harnesses: harnesses, Matches: matches, Lines: r.lines.n, After: r.after.c}, r.follow)
	})
}

const defaultUnits = "agentd,harness,web"

// extMatches: --ext ID's journalctl matches for an installed extension (root reads its ops' and hooks' lines).
func extMatches(ctx context.Context, e *cli.Env, id string) ([]string, error) {
	if err := e.Require(cli.NeedRoot, "journal --ext"); err != nil {
		return nil, err
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	installed := ops.InstalledIDs(e.FS, p)
	if !ext.IsID(id) || !slices.Contains(installed, id) {
		names := strings.Join(installed, ", ")
		if names == "" {
			names = "none"
		}
		return nil, flow.Usagef("--ext: %q is not an installed extension. Installed extensions: %s", id, names)
	}
	var units, userUnits, seen []string
	var agentsUID string
	if m := ops.InstalledManifest(e.FS, p, id); m != nil {
		units, userUnits = m.ServiceUnits(), m.AgentsServiceUnits()
	}
	if len(userUnits) > 0 {
		agentsUID = box.AgentAccountOf(p, e.Getenv, func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, e.Runner, name) }).UID
		for _, field := range []string{"_SYSTEMD_UNIT", "UNIT"} {
			res, err := e.Runner.Run(ctx, sys.Cmd{Name: "journalctl", Args: []string{"--no-pager", "-F", field}})
			if err != nil {
				return nil, err
			}
			seen = append(seen, strings.Fields(string(res.Stdout))...)
		}
	}
	return journal.ExtMatches(id, units, userUnits, agentsUID, seen), nil
}

func textArgs(q journal.Query, r *journalRequest) []string {
	args := q.Matches
	if len(args) == 0 {
		args, _ = q.UnitArgs() // the units ParseUnits checked
	}
	args = append(args, "-n", strconv.Itoa(r.lines.n))
	if r.follow {
		args = append(args, "-f")
	}
	return append(args, "--no-pager")
}

func printJSON(ctx context.Context, e *cli.Env, q journal.Query, follow bool) error {
	write := func(ev journal.Event) error {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(ev); err != nil {
			return err
		}
		_, err := e.Out.Write(render.EscapeJSON(buf.Bytes()))
		return err
	}
	if follow {
		return journal.Follow(ctx, e.Runner, q, write)
	}
	return journal.Scan(ctx, e.Runner, q, func(en journal.Entry) error { return write(journal.Event{Entry: &en}) })
}
