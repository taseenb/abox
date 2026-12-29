package life

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The installer's output: what stays visible (a line per step, a summary), what is a detail (the log, -v, Details:
// on a failure), and what each step's line says.

// details: where the run's long lines go.
func (in *Install) details() io.Writer {
	if in.detail != nil {
		return in.detail
	}
	return sys.DetailsOf(in.out)
}

// errw is standard error as the run's helpers write it: once the log started, every line of it is a detail, a
// warning shown too (quiet), or the output (not quiet: every line reaches the log).
func (in *Install) errw() io.Writer {
	if in.logStarted && in.errs != nil {
		return in.errs
	}
	if in.logStarted {
		return in.out
	}
	return in.S.Err
}

// output sets the run's writers apart, again once the log starts: quiet (Progress), the visible lines and the details
// (the log, the running step's, the output with -v); else every line on S.Out. Both reach the log.
func (in *Install) output() {
	visible := in.S.Out
	if in.log != nil {
		visible = &tee{to: in.S.Out, log: in.log}
	}
	if in.Progress == nil {
		in.out, in.detail, in.errs = visible, visible, nil
		return
	}
	var keep io.Writer = &in.pre
	if in.log != nil {
		keep = in.log
	}
	detail := io.Writer(&tee{to: &in.held, log: keep})
	if in.Opts.Verbose {
		detail = &tee{to: in.S.Out, log: detail}
	}
	errs := &warnings{detail: detail}
	if !in.Opts.Verbose {
		errs.shown = in.S.Err
	}
	in.out, in.detail, in.errs = sys.Detailed(visible, detail), detail, errs
}

// finish ends the run: the log's line; on a failure the error when nothing said it, the failing step's details (quiet,
// without -v), then the log and what to run next, on standard error and in the log. 1 failed, 130 after a signal.
func (in *Install) finish(err error) int {
	if err == nil {
		if in.logStarted {
			fmt.Fprintf(in.out, "log: %s\n", in.logFile)
		}
		return 0
	}
	w := in.S.Err
	if in.log != nil {
		w = &tee{to: in.S.Err, log: in.log}
	}
	rc := 1
	if errors.Is(err, sys.ErrInterrupted) || in.stopped() {
		rc = 130
	} else {
		if !errors.Is(err, apply.ErrSaid) {
			fmt.Fprintf(w, "abox: %s\n", err)
		}
		if text := bytes.TrimRight(bytes.TrimLeft(in.held.Bytes(), "\n"), " \n"); in.Progress != nil && !in.Opts.Verbose && len(text) > 0 {
			fmt.Fprintf(in.S.Err, "Details:\n%s\n", text)
		}
	}
	if in.logStarted {
		fmt.Fprintf(w, "abox: the install failed (exit %d). Log: %s\n", rc, in.logFile)
		fmt.Fprintln(w, "Next: run the same install again to repair the box. Or run sudo abox doctor --fix, or sudo abox uninstall.")
	}
	return rc
}

// steps are the install's, after its preflight: each titled one a line of the quiet output (its Line), but those it
// shows as a wait (Wait); one that may ask on the terminal draws no spinner (Still).
func (in *Install) steps() []Step {
	asks := in.asks()
	return []Step{
		{Title: "instance manifest", Line: "Instance manifest", Wait: true, Do: in.instanceManifest},
		{Title: "service account", Line: "Accounts", Do: in.accounts, Said: in.accountsSaid},
		{Title: "directory manifest", Line: "Directories", Wait: true, Do: in.directories},
		{Title: "host packages", Line: "Host packages", Do: in.hostPackages},
		{Title: fmt.Sprintf("tool tree (Node %s, runner, CLI, the harness's packages)", in.p.NodeVersion),
			Line: "Tool tree · Node " + in.p.NodeVersion, Do: in.toolTree},
		{Title: "runtime smoke", Line: "Runtime check", Do: in.smoke},
		{Do: func() error { in.info("installed %s and %s/abox", in.p.Tree, in.p.LocalBin); return nil }},
		{Title: "models", Line: "Models", Still: asks, Do: in.models, Said: in.modelsSaid},
		{Title: "credentials", Line: "Credentials", Still: asks, Do: in.credentials},
		{Title: "agent services and linger", Line: "Agent services", Do: func() error { return in.services().Agentd() }},
		{Title: "web UI", Line: "Web UI", Do: func() error { return in.services().Web() },
			Said: func() (string, bool) { return fmt.Sprintf("Web UI · 127.0.0.1:%d", in.p.WebPort), false }},
		{Title: "admin configuration", Line: "Admin configuration", Still: asks, Do: in.adminConfig},
		{Title: "finalize instance manifest", Line: "Manifest", Wait: true, Do: in.finalizeManifest},
		{Title: "credential validation", Line: "Credential check", Do: in.validate, Said: in.validateSaid},
		{Title: "final verification", Line: "Final check", Do: in.finalVerification, Said: in.finalSaid},
	}
}

// runSteps runs steps with the run's progress; each step's details are held from its start (Details: on its failure).
func (in *Install) runSteps(steps []Step) error {
	for i := range steps {
		do := steps[i].Do
		steps[i].Do = func() error {
			in.held.Reset()
			return do()
		}
	}
	return Steps{Out: in.out, Now: in.S.Now, Progress: in.Progress}.Run(steps).Err
}

// counted: "1 warning", "6 warnings".
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// asks: the run may ask on the terminal (a model, a key, Memory).
func (in *Install) asks() bool {
	return !in.Opts.NonInteractive && in.Prompt != nil && sys.PromptAvailable(in.getenv, in.Prompt)
}

// wait runs fn under a spinner that leaves no line (quiet); fn alone otherwise.
func (in *Install) wait(words string, fn func() error) error {
	if in.Progress == nil {
		return fn()
	}
	end := in.Progress.Start(words)
	err := fn()
	end(true, "")
	return err
}

// accountsSaid: the accounts step's line names the accounts.
func (in *Install) accountsSaid() (string, bool) {
	var names []string
	for _, a := range []*ServiceAccount{in.service, in.agents, in.dev, in.web} {
		if a != nil {
			names = append(names, a.Name)
		}
	}
	return "Accounts · " + strings.Join(names, ", "), false
}

// modelsSaid: the models step's line names the default model.
func (in *Install) modelsSaid() (string, bool) {
	if in.seedModel == "" {
		return "Models", false
	}
	return "Models · " + in.seedModel, false
}

// doctorWarnings: the warnings `abox doctor --json` counts (its object's "warn"; 0 when report is not that object).
func doctorWarnings(report []byte) int {
	var counts struct {
		Warn int `json:"warn"`
	}
	if json.Unmarshal(report, &counts) != nil {
		return 0
	}
	return counts.Warn
}

// finalSaid: the final check's line, a warning when the doctor has some (they are its to show).
func (in *Install) finalSaid() (string, bool) {
	if in.doctorWarn == 0 {
		return "Final check", false
	}
	them := "them"
	if in.doctorWarn == 1 {
		them = "it"
	}
	return fmt.Sprintf("Final check: the doctor found %s. See %s with sudo abox doctor", counted(in.doctorWarn, "warning", "warnings"), them), true
}

// checkHost is the install's preflight: quiet, one step (its rows the details), a line per warning, and an error that
// names each failure; else its rows on the output.
func (in *Install) checkHost(admin string) error {
	if in.Progress == nil {
		if pf := in.preflight(admin, in.out); pf.fail > 0 {
			return errors.New("the preflight failed. Fix the failures above and run the install again")
		}
		return nil
	}
	return in.preflightSaid(in.Progress.Start("Preflight"), in.preflight(admin, in.details()))
}

// preflightSaid ends the preflight's step: its counts, a line per warning, an error naming each failure.
func (in *Install) preflightSaid(end func(bool, string), pf *Preflight) error {
	var failed []string
	for _, r := range pf.flagged {
		switch {
		case r.status == "fail":
			failed = append(failed, r.said())
		default:
			if say, ok := in.Progress.(sayer); ok {
				say.Warn(r.said())
			}
		}
	}
	words := fmt.Sprintf("Preflight · %d ok", pf.ok)
	if pf.plan > 0 { // nothing to do is not said
		words += fmt.Sprintf(", %d to do", pf.plan)
	}
	if pf.warn > 0 {
		words += ", " + counted(pf.warn, "warning", "warnings")
	}
	if len(failed) > 0 {
		end(false, fmt.Sprintf("Preflight · %d failed", len(failed)))
		return fmt.Errorf("preflight failed: %s", strings.Join(failed, "; "))
	}
	end(true, words)
	return nil
}

// tee never stops on a write error of either side: the terminal may go away, the log may fill.
type tee struct {
	to, log io.Writer
}

func (t *tee) Write(p []byte) (int, error) {
	_, _ = t.to.Write(p)
	_, _ = t.log.Write(p)
	return len(p), nil
}

// lockedBuffer is a buffer the run's children may write from their own goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buf.Bytes())
}

func (b *lockedBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

// warningMark starts a warning's line ("abox: warning: ...", flow.Env.Warnf's and apply.Box.Warn's).
const warningMark = "abox: warning: "

// warnings is a quiet run's standard error: every line a detail, a warning's whole line shown too (nil: not shown).
type warnings struct {
	mu            sync.Mutex
	detail, shown io.Writer
	line          []byte
}

func (w *warnings) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = w.detail.Write(p)
	if w.shown == nil {
		return len(p), nil
	}
	w.line = append(w.line, p...)
	for {
		i := bytes.IndexByte(w.line, '\n')
		if i < 0 {
			break
		}
		if bytes.HasPrefix(w.line, []byte(warningMark)) {
			_, _ = w.shown.Write(w.line[:i+1])
		}
		w.line = w.line[i+1:]
	}
	if len(w.line) > 64<<10 { // a child's line with no end is not a warning
		w.line = nil
	}
	return len(p), nil
}

// refusal: an extension whose credentials did not pass its test (refused, or its service did not answer), and how to seal
// others.
type refusal struct{ id, seal string }

// validateSaid: the credential check's line, a warning naming what to run when an extension's credentials did not pass.
func (in *Install) validateSaid() (string, bool) {
	switch len(in.refused) {
	case 0:
		if len(in.unready) > 0 { // not sealed yet is not a refusal: the command that connects it
			return fmt.Sprintf("%s: not connected yet. Run %s", in.unready[0].id, in.unready[0].seal), true
		}
		return "Credential check", false
	case 1:
		r := in.refused[0]
		return fmt.Sprintf("Credential check: %s's credentials did not pass. See why with sudo abox auth test %s. Replace them with %s", r.id, r.id, r.seal), true
	}
	var ids []string
	for _, r := range in.refused {
		ids = append(ids, r.id)
	}
	return fmt.Sprintf("Credential check: the credentials of %s did not pass. See why with sudo abox auth test", strings.Join(ids, ", ")), true
}

// sealShort: the command that seals an extension's credentials again, its first used supplied one's named, the others
// after (a credential its op seals names the op's command; one the options leave unused is left out).
func sealShort(m *ext.Manifest, options map[string]any) string {
	cmds := sealCommands(m, options)
	switch len(cmds) {
	case 0:
		return "abox ext op " + m.ID
	case 1:
		return "sudo abox " + cmds[0]
	}
	var rest []string
	for _, c := range cmds[1:] {
		if name, ok := strings.CutPrefix(c, "auth set "); ok && strings.HasPrefix(cmds[0], "auth set ") {
			rest = append(rest, name)
		} else {
			rest = append(rest, "sudo abox "+c)
		}
	}
	return "sudo abox " + cmds[0] + " (or " + strings.Join(rest, ", ") + ")"
}

// sealCommands: the commands (without sudo abox) that seal m's supplied credentials the options use, by name, once each.
func sealCommands(m *ext.Manifest, options map[string]any) []string {
	var names, out []string
	for name, c := range m.Credentials {
		if c.Supplied && m.NotUsed(name, options) == "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if c := m.SealCommand(name); !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// closing: the install's whole account in the details (its log), and its summary: where it is, what holds agentd back
// and the command to run next; none under an upgrade, whose own summary follows.
func (in *Install) closing(sa ServiceAccount) {
	raw, _ := in.S.FS.ReadFile(filepath.Join(in.Src, "VERSION"))
	version := strings.TrimSpace(string(raw))
	if version == "" {
		version = "0.1.0-dev"
	}
	in.account(sa, version)
	if in.getenv(engine.UpgradeSnapshotEnv) != "" {
		return
	}
	p := in.p
	fmt.Fprintf(in.out, "abox %s is installed in %s and runs as the service account %s. Open the web UI with sudo abox web.\n", version, p.Tree, sa.Name)
	fmt.Fprint(in.out, in.hs.chosenFor())
	cfg := apply.ReadConfig(in.S.FS, p.ConfigDeployed)
	switch {
	case in.hs == nil || in.hs.id == "":
		fmt.Fprintf(in.out, "No harness is installed, so no work starts. Add one with %s\n", ext.AddCommand(in.hs.addable()))
	case in.lacksRepoHost(cfg):
		fmt.Fprintln(in.out, apply.NoRepoHost(in.S.FS, p, ", so it stays on standby")+".")
	case len(cfg.RepoSlugs()) == 0:
		fmt.Fprintln(in.out, "The box is on standby until you add a repository. Run sudo abox repos add, then sudo abox standby off")
	default:
		fmt.Fprintln(in.out, "The box is on standby. Run sudo abox standby off when sudo abox doctor is clean")
	}
	if in.Opts.NoDefaults {
		fmt.Fprintln(in.out, "The release's default extensions are left out (--ext none). Add one later with sudo abox ext add ID")
	}
}

// lacksRepoHost: the box's needs, as abox status reads them, name a repo host, so repos add cannot run.
func (in *Install) lacksRepoHost(cfg *box.Config) bool {
	inst, err := box.LoadInstance(in.S.FS, in.p.Instance)
	if err != nil {
		return false
	}
	state, err := ext.StateOf(inst)
	if err != nil {
		return false
	}
	cat, _ := apply.Catalog(in.S.FS, in.p.Tree, in.p)
	needs := ext.BoxNeeds(cat, state, func(id string) bool { return cfg.Extension(id) != nil })
	return slices.ContainsFunc(needs, func(n ext.Need) bool { return n.Contract == ext.RepoHostContract })
}

// account is the install's closing block, every path it made: a detail.
func (in *Install) account(sa ServiceAccount, version string) {
	p := in.p
	admin := in.adminHome
	details := in.details()
	fmt.Fprintf(details, `
abox install complete (abox %s).

  Account:  %s (uid %s), home %s
  Tools:    %s
  Harness:  %s
  Config:   %s/.abox/config.json (source, admin-owned)
            %s (deployed copy)
%s  Services: abox-agentd.service + the harness's (abox ext list)
  Web UI:   abox-web.service (127.0.0.1:%d): sudo abox web prints a login link
  Manifest: %s
  Logs:     %s

The box starts on standby (%s exists).
Run sudo abox standby off when sudo abox doctor is clean.

  Status:    abox status
  Doctor:    sudo abox doctor
  Config:    abox config validate   /   sudo abox config sync
  Uninstall: sudo abox uninstall --dry-run
             sudo abox uninstall
`, version, sa.Name, sa.UID, sa.Home, p.Tree, in.hs.said(), admin,
		p.ConfigDeployed, in.hs.managed(p.Etc), p.WebPort, p.Instance, p.LogDir, p.Paused)
}
