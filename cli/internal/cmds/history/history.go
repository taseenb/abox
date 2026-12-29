// Package history holds `abox history`: one line per run from runs.jsonl (redacted; the service account's, hence root).
package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

const DefaultCount = 20

func Register(reg *cli.Registry) { reg.Add(command()) }

// History is the runs, oldest first; its JSON is the bare array.
type History struct {
	Runs []box.RunSummary

	missing string // the ledger that does not exist yet (the box's own human text only)
	empty   string // with a filter and no run of it: what was looked through (the box's own human text only)
}

func (h History) MarshalJSON() ([]byte, error) {
	runs := h.Runs
	if runs == nil {
		runs = []box.RunSummary{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(runs); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func (h *History) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(&h.Runs)
}

func (h History) Human(w io.Writer, _ *render.Renderer) {
	if h.missing != "" {
		fmt.Fprintf(w, "no runs recorded yet (%s does not exist)\n", h.missing)
		return
	}
	if len(h.Runs) == 0 {
		if h.empty != "" {
			fmt.Fprintln(w, h.empty)
			return
		}
		fmt.Fprintln(w, "no runs recorded")
		return
	}
	widths := columnWidths(h.Runs)
	row(w, widths, "TIME (UTC)", "RUN", "REPO#ISSUE", "TRIGGER", "OUTCOME", "PR", "DURATION", "COST", "REVIEW", "HARNESS", "MODELS")
	for _, r := range h.Runs {
		when := strings.Replace(r.Started, "T", " ", 1)
		if len(when) > 16 {
			when = when[:16]
		}
		trigger := "-"
		if t := cell(r.Trigger); r.Trigger != nil && r.Trigger != false {
			trigger = t
		}
		outcome := box.Shown(r.RunWords(), cell(r.Outcome))
		if r.Kind == "correction" {
			outcome = "fix: " + outcome
		}
		pr := changeCell(r)
		cost := "-"
		if r.CostUSD != nil {
			cost = render.USDString(r.CostUSD.String())
		}
		review := "-"
		if r.ReviewRounds != nil {
			verdict := "-"
			if r.LastReviewVerdict != nil {
				verdict = *r.LastReviewVerdict
			}
			review = tsv(r.ReviewRounds.String() + "/" + verdict)
		}
		models, harness := "-", "-"
		if len(r.Models) > 0 {
			models = tsv(strings.Join(r.Models, ","))
		}
		if r.Harness != "" {
			harness = tsv(r.Harness)
		}
		row(w, widths, tsv(when), tsv(r.RunID), threadCell(r), trigger, outcome, pr, Duration(r.DurationS), cost, review, harness, models)
	}
}

// columnWidths: each column's width but the last; REPO#ISSUE's counts a project run's ` (NAME)` suffix, so the next
// column lines up whatever the rows hold.
func columnWidths(runs []box.RunSummary) []int {
	widths := []int{16, 26, 30, 14, 18, 6, 8, 8, 16, 12}
	for _, r := range runs {
		widths[2] = max(widths[2], len(threadCell(r)))
	}
	return widths
}

// row pads by bytes; the run id (26 chars) follows the time.
func row(w io.Writer, widths []int, cells ...string) {
	var b strings.Builder
	for i, c := range cells {
		b.WriteString(c)
		if i < len(widths) {
			if pad := widths[i] - len(c); pad > 0 {
				b.WriteString(strings.Repeat(" ", pad))
			}
			b.WriteString("  ")
		}
	}
	b.WriteString("\n")
	fmt.Fprint(w, b.String())
}

func cell(v any) string { return tsv(box.Text(v)) }

// threadCell: the run's thread, with a project run's project after it (o/r#1 (shop)).
func threadCell(r box.RunSummary) string {
	t := cell(r.Thread)
	if t == "" {
		t = "-"
	}
	if r.Project != "" {
		t += " (" + tsv(r.Project) + ")"
	}
	return t
}

// changeCell: the change as read next to its repository (o/r#101 in o/r is #101), "-" for none.
func changeCell(r box.RunSummary) string {
	if r.Change == nil || *r.Change == "" {
		return "-"
	}
	repo, _ := r.Repo.(string)
	return tsv(box.ShortID(repo, *r.Change))
}

func tsv(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`).Replace(s)
}

func Duration(s int64) string {
	switch {
	case s < 0:
		return "?"
	case s >= 3600:
		return fmt.Sprintf("%dh%02dm", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	}
	return strconv.FormatInt(s, 10) + "s"
}

type request struct {
	count int
	box.RunFilter
}

// noRuns: the empty answer of a filter, read from the whole ledger or (cut) its last LedgerLimit.
func (r *request) noRuns(file string, cut bool) string {
	of := r.Repo
	if r.Project != "" {
		of = "the project " + r.Project
	}
	if cut {
		return fmt.Sprintf("no runs of %s in the last %d MiB of %s", render.Safe(of), box.LedgerLimit>>20, file)
	}
	return fmt.Sprintf("no runs of %s in %s", render.Safe(of), file)
}

func command() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"history"},
		Args:    "[RUN]",
		Summary: "list the runs, or show one run",
		Long:    "With RUN, its stages, sessions and steps.",
		Examples: []string{
			"sudo abox history 4f2a9c1e",
		},
		Where:     cli.OnBox,
		SudoOnBox: true,
		Remote:    cli.RemoteDecode,
		Decode:    decode,
		ClientRun: clientRun,
	}, func(fs *flag.FlagSet, r *request) {
		fs.IntVar(&r.count, "n", DefaultCount, "the last `N` runs (0 for all)")
		fs.Func("repo", "only `OWNER/REPO`'s runs", func(v string) error {
			if v == "" {
				return errors.New("--repo needs OWNER/REPO")
			}
			r.Repo = v
			return nil
		})
		fs.Func("project", "only the runs of the project `NAME`", func(v string) error {
			if v == "" {
				return errors.New("--project needs NAME")
			}
			r.Project = v
			return nil
		})
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("history takes at most one run id, got %q", args[1])
		}
		if r.count < 0 {
			return nil, flow.Usagef("-n takes a number of runs. 0 shows every run")
		}
		if r.Repo != "" && r.Project != "" {
			return nil, flow.Usagef("history takes --repo or --project, not both")
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		e.WarnNoModel(p)
		file := box.LedgerFile(p)
		one := ""
		if len(args) == 1 {
			one = args[0]
		}
		data, cut, err := readLedger(p.Home, file, r.count, r.RunFilter, one)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return History{missing: file}, nil
		case errors.Is(err, fs.ErrPermission):
			// the state directory is the service account's: out of reach for anyone else
			return nil, errors.New("run history needs root. Run sudo abox history")
		case err != nil:
			return nil, fmt.Errorf("could not read %s: %w", file, err)
		}
		if len(args) == 1 {
			run := args[0]
			if ops.IsShortRun(run) {
				// a run's last 8 hex digits: the one run of the ledger read whose id ends with them
				if run, err = ops.ResolveRun(run, box.RunIDsOf(data, "-"+run)); err != nil {
					return nil, err
				}
			}
			d, ok := box.DetailOf(data, run, e.Now())
			d.Run = withWords(ops.ReadStatus(p), d.Run)
			if !ok {
				if cut {
					return nil, fmt.Errorf("no run %s in the last %d MiB of %s. Older runs are not shown", render.Safe(run), box.LedgerLimit>>20, file)
				}
				return nil, fmt.Errorf("no run %s in %s", render.Safe(run), file)
			}
			return Detail{d}, nil
		}
		runs := box.SummarizeOf(data, r.RunFilter, e.Now())
		if cut && (r.count == 0 || r.count > len(runs)) {
			e.Warnf("the ledger is larger than %d MiB, so older runs are not shown", box.LedgerLimit>>20)
		}
		if r.count > 0 && len(runs) > r.count {
			runs = runs[len(runs)-r.count:]
		}
		status := ops.ReadStatus(p)
		for i := range runs {
			runs[i] = withWords(status, runs[i])
		}
		h := History{Runs: runs}
		if len(runs) == 0 && (r.Repo != "" || r.Project != "") {
			h.empty = r.noRuns(file, cut)
		}
		return h, nil
	})
}

// withWords gives r its source's and repo host's words from status.json (neutral when none).
func withWords(status *box.StatusDoc, r box.RunSummary) box.RunSummary {
	source, _ := r.Source.(string)
	if w := status.Words(source); w != box.NeutralWords {
		r.Words = &w
	}
	return r
}

// readLedger reads the ledger from its end through the home's rules (no link followed, a FIFO or device refused without
// blocking), up to box.LedgerLimit; with count > 0 and no run asked, it stops once count runs (of f) have their
// start read. cut: older lines were not read and runs without a read start are left out.
func readLedger(home, file string, count int, f box.RunFilter, run string) (data []byte, cut bool, err error) {
	h, err := sys.OpenHome(home, -1, -1)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = h.Close() }()
	info, err := h.Lstat(file)
	if err != nil {
		return nil, false, err
	}
	var read int64
	started := map[string]bool{}
	var carry []byte // the start of the line the newer block began in
	data, err = h.ReadRegularTail(file, box.LedgerBlock, box.LedgerLimit, func(block []byte) bool {
		read += int64(len(block))
		if read+box.LedgerBlock > box.LedgerLimit {
			return true // the next block would pass the limit: what was read is shown
		}
		if count == 0 || run != "" {
			return false
		}
		text := append(append([]byte{}, block...), carry...)
		first := bytes.IndexByte(text, '\n')
		if first < 0 {
			carry = text
			return false
		}
		carry = text[:first]
		for _, line := range bytes.Split(text[first+1:], []byte("\n")) {
			if id, ok := box.RunStartOf(line, f); ok {
				started[id] = true
			}
		}
		return len(started) >= count
	})
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) < info.Size() {
		return box.StartedRunsOnly(data), true, nil
	}
	return data, false, nil
}

func decode(raw []byte) (cli.Result, error) {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '{' {
		return cli.DecodeAs[Detail](raw)
	}
	return cli.DecodeAs[History](raw)
}

type Detail struct {
	box.RunDetail
}

// writeFiles: a head, with where the files stand, and a line for each file; nothing when there is none.
func writeFiles(w io.Writer, head, stand string, files *box.RunFiles) {
	if files == nil {
		return
	}
	if stand != "" {
		head += " " + tsv(stand)
	}
	fmt.Fprintf(w, "  %s\n", head)
	for _, line := range files.Lines() {
		fmt.Fprintf(w, "  - %s\n", tsv(line))
	}
}

func (d Detail) Human(w io.Writer, _ *render.Renderer) {
	r := d.Run
	fmt.Fprintf(w, "run %s  %s  %s  %s\n", r.RunID, threadCell(r), r.Kind, box.Shown(r.RunWords(), cell(r.Outcome)))
	if r.Reason != nil {
		fmt.Fprintf(w, "  reason:   %s\n", tsv(r.ReasonWords()))
	}
	if d.Class != "" {
		fmt.Fprintf(w, "  class:    %s\n", d.Class)
	}
	if len(d.Recover) > 0 {
		fmt.Fprintln(w, "  recover:")
		for _, line := range d.Recover {
			fmt.Fprintf(w, "  - %s\n", tsv(line))
		}
	}
	if d.Approves != "" {
		fmt.Fprintf(w, "  approves: run %s\n", tsv(d.Approves))
	}
	writeFiles(w, "security-sensitive:", d.GuardedWords(), d.Guarded)
	writeFiles(w, "high-risk:", "", d.HighRisk)
	pr, cost := changeCell(r), "-"
	if r.CostUSD != nil {
		cost = render.USDString(r.CostUSD.String())
	}
	fmt.Fprintf(w, "  started:  %s  duration %s  cost %s  PR %s\n", r.Started, Duration(r.DurationS), cost, pr)
	if r.Harness != "" {
		fmt.Fprintf(w, "  harness:  %s\n", tsv(r.Harness))
	}
	if len(r.Models) > 0 {
		fmt.Fprintf(w, "  models:   %s\n", strings.Join(r.Models, ", "))
	}
	if r.Project != "" {
		fmt.Fprintf(w, "  project:  %s, repositories %s\n", tsv(r.Project), tsv(strings.Join(r.Repos, ", ")))
	}
	if len(d.Stages) > 0 {
		fmt.Fprintln(w, "\nSTAGES")
		tbl := render.Table{}
		for _, s := range d.Stages {
			tbl.Row(s.TS, box.Shown(r.RunWords(), s.Stage), tsv(s.Detail))
		}
		_ = tbl.Write(w)
	}
	if len(d.Sessions) > 0 {
		fmt.Fprintln(w, "\nSESSIONS")
		tbl := render.Table{}
		tbl.Row("AGENT", "MODEL", "COST", "TOKENS IN/OUT", "STARTED", "ENDED")
		for _, s := range d.Sessions {
			cost, tokens := "-", "-"
			if s.CostUSD != nil {
				cost = render.USDString(s.CostUSD.String())
			}
			if s.Tokens != nil {
				tokens = fmt.Sprintf("%d/%d", s.Tokens.Input, s.Tokens.Output)
			}
			tbl.Row(orDash(s.Name()), orDash(s.Model), cost, tokens, orDash(s.StartedAt), orDash(s.EndedAt))
		}
		_ = tbl.Write(w)
	}
	if len(d.Steps) > 0 {
		fmt.Fprintln(w, "\nSTEPS")
		tbl := render.Table{}
		for _, s := range d.Steps {
			took := "-"
			if s.MS != nil {
				took = Duration(*s.MS / 1000)
			}
			tbl.Row(box.Shown(r.RunWords(), s.Step), orDash(s.Outcome), took, orDash(s.Started))
		}
		_ = tbl.Write(w)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return tsv(s)
}
