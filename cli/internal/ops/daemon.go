package ops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/sys"
)

// standby.on and standby.off create and remove the STANDBY file agentd reads: the box starts no new work, and the
// running tasks go on. standby.on keeps a file already there, so its time is when the standby began.
// sources.skip asks agentd to drop every source's cursor: each starts from now, and what came before is skipped.

func init() {
	register(
		&Op{Name: "standby.on", Write: true, Root: true, Timeout: 10 * time.Second, Decode: strict[NoArgs], Run: typed(standbyOn)},
		&Op{Name: "standby.off", Write: true, Root: true, Timeout: 10 * time.Second, Decode: strict[NoArgs], Run: typed(standbyOff)},
		&Op{Name: "sources.skip", Write: true, Root: true, Timeout: taskTimeout, Decode: strict[NoArgs], Run: typed(sourcesSkip)},
		&Op{Name: "audit.list", Root: true, Timeout: 10 * time.Second, Decode: strict[AuditListArgs], Run: typed(auditList)},
	)
}

type Switched struct {
	Standby bool   `json:"standby"`
	File    string `json:"file"`
	// Since: when the standby began, the file's time (RFC 3339, UTC); for standby.off the standby it ended. Absent
	// when the box was not on standby.
	Since string `json:"since,omitempty"`
	Runs  int    `json:"-"`
}

// StandbySince: the standby file's time, RFC 3339 in UTC, or "" when there is no file.
func StandbySince(f sys.FS, path string) string {
	info, err := f.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return info.ModTime().UTC().Format(time.RFC3339)
}

// StandbyFor: how long the box has been on standby, in the words the question uses ("40 min", "5 h").
func StandbyFor(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h", int(d.Hours()))
}

func standbyOn(_ context.Context, d Deps, _ NoArgs) (Switched, error) {
	p := d.P
	// `install -m 0644 /dev/null STANDBY`: an empty file, world-readable (the daemon's account reads it); one already
	// there is kept, so its time stays the standby's start
	if StandbySince(d.S.FS, p.Paused) == "" {
		if err := d.S.FS.WriteFile(p.Paused, nil, 0o644); err != nil {
			return Switched{}, fmt.Errorf("could not create %s: %w", p.Paused, err)
		}
	}
	return Switched{Standby: true, File: p.Paused, Since: StandbySince(d.S.FS, p.Paused), Runs: diag.RunsInFlight(d.S, p)}, nil
}

func standbyOff(_ context.Context, d Deps, _ NoArgs) (Switched, error) {
	p := d.P
	since := StandbySince(d.S.FS, p.Paused)
	if err := d.S.FS.Remove(p.Paused); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Switched{}, fmt.Errorf("could not remove %s: %w", p.Paused, err)
	}
	return Switched{Standby: false, File: p.Paused, Since: since}, nil
}

// SkippedSource: a source whose cursor agentd dropped, with its last acknowledgement's time (absent: its cursor
// holds none). agentd asks it at once, so it reads from the skip; From: its floor or a back-off holds
// that ask until then. A source that takes the skip's time still reads from the skip; one that does not reads
// from that ask.
type SkippedSource struct {
	Source string `json:"source"`
	At     string `json:"at,omitempty"`
	From   string `json:"from,omitempty"`
}

// SourcesSkipped: agentd's answer to skip: done, with the sources it skipped (by name), or queued when busy (the skip
// runs at its next tick).
type SourcesSkipped struct {
	Answer  string          `json:"answer"`
	Why     string          `json:"why,omitempty"`
	Skipped []SkippedSource `json:"skipped"`
}

func sourcesSkip(ctx context.Context, d Deps, _ NoArgs) (SourcesSkipped, error) {
	via := ViaCLI
	if d.Actor.Via == ViaWeb {
		via = ViaWeb
	}
	var out SourcesSkipped
	if err := controlCall(ctx, "POST", "/control", map[string]any{"verb": "skip", "via": via}, &out); err != nil {
		return SourcesSkipped{}, err
	}
	switch out.Answer {
	case "done", "queued":
		if out.Skipped == nil {
			out.Skipped = []SkippedSource{}
		}
		return out, nil
	}
	return SourcesSkipped{}, fmt.Errorf("agentd answered %q, not done or queued", out.Answer)
}
