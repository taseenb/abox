package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/flow"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup/setupcli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

type installRequest struct {
	sourceFlags
	repos          string
	name           string
	nonInteractive bool
	exts           extList
	harness        string
	credentials    pairList
	options        pairList
}

func (d *deploy) installCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"install"},
		Args:    "DESTINATION",
		Summary: "install abox on a computer or VM over SSH and register it",
		Long:    "DESTINATION is USER@ADDRESS: a USER with sudo, not root. It asks for model keys.",
		Examples: []string{
			"abox install admin@203.0.113.7",
		},
		// On a box `sudo abox install --source DIR` or a tree's bin/abox (ABOX_SRC) hands over to DIR's installer.
		Raw: &cli.RawForm{Wants: func(e *cli.Env, args []string) bool {
			return e.Getenv("ABOX_INSTALL_BOX") == "1" || ((e.OnABox() || e.Getenv("ABOX_SRC") != "") && boxInstall(args))
		}, Run: d.runBoxInstall},
		Where:  cli.OnClient,
		NoJSON: true,
		// the box's installer shows its steps: without ssh -t, this machine's terminal draws its spinner
		Progress: true,
	}, func(fs *flag.FlagSet, r *installRequest) {
		r.sourceFlags.declare(fs, " (default: the client's)")
		fs.StringVar(&r.repos, "repos", "", "an owner/repo `LIST` to set up, comma-separated")
		fs.StringVar(&r.name, "name", "", "this machine's `NAME` for the box (default: the host name's first part)")
		fs.BoolVar(&r.nonInteractive, "non-interactive", false, "ask nothing; credentials come from --credential")
		fs.Var(&r.credentials, "credential", "seal a credential or a provider_<id> key from the box's file, `NAME=PATH` (repeatable)")
		fs.Var(&r.options, "option", "set `ID.KEY=VALUE` on an added extension (repeatable)")
		fs.Var(&r.exts, "ext", "add the extension `ID` (repeatable)")
		fs.StringVar(&r.harness, "harness", "", "harness `IDS` to add, comma-separated, or none; the first is the default")
	}, d.runInstall)
}

type Installed struct {
	Box        string     `json:"box"`
	Dest       string     `json:"dest"`
	Version    string     `json:"version"`
	Registered bool       `json:"registered"`
	Next       []NextStep `json:"next,omitempty"` // what the box still lacks, before doctor and web
	hint       string     // this machine's command for the box (cli.Env.BoxHint); `abox -b BOX ` when unset
}

// NextStep is one line of an end's next steps: a command and what it does.
type NextStep struct {
	Command string `json:"command"`
	Why     string `json:"why"`
}

// Human: where it is installed, then the next steps.
func (i Installed) Human(w io.Writer, _ *render.Renderer) {
	registered := ""
	if i.Registered {
		registered = ", registered as " + i.Box
	}
	fmt.Fprintf(w, "abox %s is installed on %s (ssh %s)%s\n", i.Version, i.Box, i.Dest, registered)
	h := hintFor(i.hint, i.Box)
	writeNext(w, append(append([]NextStep(nil), i.Next...), NextStep{h + "doctor", "check the install"}, NextStep{h + "web", "open the web UI through an SSH tunnel"}))
}

func writeNext(w io.Writer, steps []NextStep) {
	fmt.Fprintln(w, "next:")
	tbl := render.Table{Indent: "  "}
	for _, s := range steps {
		tbl.Row(s.Command, s.Why)
	}
	_ = tbl.Write(w)
}

// credState: one credential of the box's auth status, as the install's end reads it.
type credState struct {
	Owner string `json:"owner"`
	// NotConnected: its extension's connect command when the box reports it not connected yet (engine.NotConnected)
	NotConnected string `json:"not_connected,omitempty"`
}

// boxState: what an install's end reads from the box; known is false when a read failed.
type boxState struct {
	known, paused bool
	repos         int
	needs         []ext.Need        // what the box lacks to start work (its status's needs)
	notConnected  map[string]string // an extension not connected yet: the command that connects it
	setups        []*ext.Manifest   // the declared setups the box reports not connected (withSetups)
}

func (d *deploy) readState(ctx context.Context, e *cli.Env, box remote.Box) boxState {
	var auth struct {
		Credentials []credState `json:"credentials"`
	}
	var repos struct {
		Repos *[]string `json:"repos"`
	}
	var status struct {
		Paused *bool      `json:"paused"`
		Needs  []ext.Need `json:"needs"`
	}
	for _, read := range []struct {
		verb []string
		root bool
		into any
	}{{[]string{"auth", "status"}, true, &auth}, {[]string{"repos", "list"}, false, &repos}, {[]string{"status"}, false, &status}} {
		out, err := d.client.Exec(ctx, e.Session, remote.Request{From: e, Box: box, Verb: read.verb, Mode: remote.ModeDecode, Root: read.root})
		if err != nil || json.Unmarshal(out.Stdout, read.into) != nil {
			return boxState{}
		}
	}
	if repos.Repos == nil || status.Paused == nil {
		return boxState{}
	}
	st := boxState{known: true, paused: *status.Paused, repos: len(*repos.Repos), needs: status.Needs}
	st.notConnected = map[string]string{}
	for _, c := range auth.Credentials {
		if c.NotConnected != "" {
			st.notConnected[c.Owner] = c.NotConnected
		}
	}
	return st
}

// lacks: the box's status says it has no provider of contract (false when unread).
func (st boxState) lacks(contract string) bool {
	for _, n := range st.needs {
		if n.Contract == contract {
			return true
		}
	}
	return false
}

// next: the steps the box still needs (none when unread); the declared setups and repos are left out when the install
// asks them itself.
func (st boxState) next(hint string, setups, repos bool) []NextStep {
	if !st.known {
		return nil
	}
	var steps []NextStep
	for _, n := range st.needs {
		adds := make([]string, len(n.Providers))
		for i, id := range n.Providers {
			adds[i] = hint + "ext add " + id
		}
		if len(adds) > 0 {
			steps = append(steps, NextStep{strings.Join(adds, " or "), "the box has no " + n.Thing() + ", so no work starts"})
		}
	}
	for _, m := range st.setups {
		if setups {
			steps = append(steps, setupStep(hint, m))
		}
	}
	if st.repos == 0 && repos && !st.lacks(ext.RepoHostContract) {
		steps = append(steps, NextStep{hint + "repos add", "add a repository for the agents"})
	}
	if st.paused {
		steps = append(steps, NextStep{hint + "standby off", "the box is on standby: let it work"})
	}
	return steps
}

var repoSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+$`)

func checkRepos(list string) error {
	if list == "" {
		return nil
	}
	slugs := strings.Split(list, ",")
	if len(slugs) > 50 {
		return flow.Usagef("--repos: more than 50 repositories")
	}
	for _, s := range slugs {
		if !repoSlug.MatchString(s) {
			return flow.Usagef("--repos: %q is not a repository. Write each one as OWNER/REPO, separated by commas", s)
		}
	}
	return nil
}

func deriveName(dest remote.Dest) string {
	host := dest.Target
	if i := strings.LastIndexByte(host, '@'); i >= 0 {
		host = host[i+1:]
	}
	label := strings.ToLower(strings.SplitN(host, ".", 2)[0])
	label = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '-'
	}, label)
	label = strings.Trim(label, "-")
	if label == "" || label[0] < 'a' || label[0] > 'z' {
		return "host"
	}
	if len(label) > 32 {
		label = strings.TrimRight(label[:32], "-")
	}
	return label
}

func (d *deploy) runInstall(ctx context.Context, e *cli.Env, r *installRequest, args []string) (cli.Result, error) {
	if len(args) != 1 {
		return nil, flow.Usagef("install needs one DESTINATION (user@host), but got %d arguments", len(args))
	}
	dest, err := remote.ParseDest(args[0])
	if err != nil {
		return nil, flow.Usagef("%v", err)
	}
	if err := r.sourceFlags.checkInstall(); err != nil {
		return nil, err
	}
	if err := checkRepos(r.repos); err != nil {
		return nil, err
	}
	for _, c := range r.credentials {
		if _, path, _ := strings.Cut(c, "="); path == "-" {
			return nil, flow.Usagef("--credential %s must name a file on the box, because standard input carries the sudo password", c)
		}
	}

	// settled before anything is sent: an installed box that cannot be registered is a bad ending
	reg, err := d.client.Resolver().Registry()
	if err != nil {
		return nil, err
	}
	box := remote.Box{Name: r.name, Dest: args[0]}
	registered := false
	for _, b := range reg.Boxes() {
		if known, err := remote.ParseDest(b.Dest); err == nil && known == dest {
			if r.name != "" && r.name != b.Name {
				return nil, fmt.Errorf("%s is already registered as %s: drop --name, or abox remove %s first", args[0], b.Name, b.Name)
			}
			box, registered = b, true
			break
		}
	}
	if !registered {
		if box.Name == "" {
			box.Name = deriveName(dest)
			if remote.ValidateName(box.Name, e.Registry.HasWord) != nil { // a host called "status": it is a command
				box.Name = "host"
			}
		}
		if err := reg.Add(box, e.Registry.HasWord); err != nil { // in memory: it is saved when the install has worked
			if r.name == "" {
				return nil, fmt.Errorf("%w. Choose the box's name with --name", err)
			}
			return nil, err
		}
	}

	q, done := e.Quiet()
	res, err := d.install(ctx, e, q, r, target{dest: args[0], box: box, registered: registered, reg: reg})
	return res, done(err)
}

// target: where an install goes, and whether this machine has it registered already.
type target struct {
	dest       string
	box        remote.Box
	registered bool
	reg        *remote.Registry
}

// install runs the client's install with q quiet (e the command's own Env, which relays the box's steps): the box
// checked (asked without a spinner: ssh may ask for a key or a password), the tree sent, the box's installer, the
// registration, then the next steps or, on a terminal, the App's question and the repositories' wizard.
func (d *deploy) install(ctx context.Context, e, q *cli.Env, r *installRequest, t target) (cli.Result, error) {
	box, dest := t.box, t.dest
	p, err := d.client.Preflight(ctx, q.Session, box)
	if err != nil {
		return nil, flow.WithExitCode(err)
	}
	if err := refuseHost(p, dest, true); err != nil {
		return nil, err
	}
	if p.AboxInstalled {
		version := "abox"
		if p.AboxVersion != "" {
			version += " " + p.AboxVersion
		}
		// a box registered here: its hint; one not registered yet is named
		hint := "abox -b " + box.Name + " "
		if t.registered {
			hint = e.BoxHint(box.Name)
		}
		upgrade := fmt.Sprintf("%supgrade %s", hint, r.sourceFlags.asArgs())
		if t.registered {
			return nil, fmt.Errorf("%s is already installed on %s, registered as %s. Upgrade it with %s", version, dest, box.Name, upgrade)
		}
		return nil, fmt.Errorf("%s is already installed on %s. Register it with abox add %s %s, then upgrade it with %s", version, dest, box.Name, dest, upgrade)
	}
	say(q, ui.OK, fmt.Sprintf("Checked %s · %s: no abox yet", dest, p.Describe()))

	tree, err := r.sourceFlags.tree(ctx, q, p.Arch)
	if err != nil {
		return nil, err
	}
	if ids := tree.ExtensionIDs(); len(ids) > 0 {
		for _, id := range r.exts {
			if !slices.Contains(ids, id) {
				return nil, flow.Usagef("%v", ext.UnknownID(id, ids))
			}
		}
	}
	dir, err := d.send(ctx, q, box, tree)
	if err != nil {
		return nil, flow.WithExitCode(err)
	}
	keep := false
	defer func() {
		if !keep {
			d.unstage(ctx, e, box, dir)
		}
	}()

	installerArgs := []string{"--admin-user", p.User}
	if r.repos != "" {
		installerArgs = append(installerArgs, "--repos", r.repos)
	}
	if r.nonInteractive {
		installerArgs = append(installerArgs, "--non-interactive")
	}
	wizard := !r.nonInteractive && r.repos == "" && !e.JSON
	if wizard {
		installerArgs = append(installerArgs, "--no-repos-wizard")
	}
	for _, c := range r.credentials {
		installerArgs = append(installerArgs, "--credential", c)
	}
	for _, o := range r.options {
		installerArgs = append(installerArgs, "--option", o)
	}
	for _, id := range r.exts {
		installerArgs = append(installerArgs, "--ext", id)
	}
	if r.harness != "" {
		installerArgs = append(installerArgs, "--harness", r.harness)
	}
	req := remote.Request{Box: box, Program: []string{"bash", dir + "/install.sh"}, Args: installerArgs, Mode: remote.ModeInteractive, Root: true}
	if r.nonInteractive {
		req.Mode = remote.ModePassthrough
	}
	if r.nonInteractive {
		fmt.Fprintf(sys.DetailsOf(q.Out), "running the installer on %s as root, without questions\n", dest)
	} else {
		fmt.Fprintf(sys.DetailsOf(q.Out), "running the installer on %s as root. It asks its questions on the box's terminal\n", dest)
	}
	if err := d.runInstaller(ctx, e, req); err != nil {
		if ended(err) {
			keep = true
			return nil, cutOff(e, "the installer", dest, dir, "Check what it did with ssh "+dest+", and run sudo abox doctor there if abox got that far. Then run the same command again, which repairs an install. Remove "+dir+" when it is no longer needed.", err)
		}
		var refused *remote.RemoteError
		if !errors.As(err, &refused) || refused.NeverRan { // the client or ssh stopped it: their words, not "the installer failed"
			return nil, flow.WithExitCode(fmt.Errorf("the installer did not run on %s: %w", dest, err))
		}
		code, _ := remote.ExitCodeOf(err)
		return nil, &flow.ExitError{Code: max(code, 1), Err: errors.New("the installer failed on " + dest + ". Fix the problem it shows above, then run the same command again to repair the install")}
	}

	saved := true
	if !t.registered {
		if err := t.reg.Save(); err != nil {
			saved = false
			e.Warnf("abox is installed, but %s could not be registered (%v). Register it with abox add %s %s", box.Name, err, box.Name, dest)
		}
	}
	res := Installed{Box: box.Name, Dest: dest, Version: tree.Version, Registered: !t.registered, hint: render.ClientHint(box.Name, saved && t.reg.Default() == box.Name)}
	state := d.readState(ctx, q, box)
	state.withSetups(declaredSetups(r, tree))
	if wizard && saved && e.Executable != nil {
		if self, err := e.Executable(); err == nil {
			// the question to connect the repo host now and the repositories' wizard follow: their steps are theirs
			res.Next = state.next(res.hint, false, false)
			res.Human(q.Out, e.Render)
			for _, m := range state.setups {
				d.offerDeclared(ctx, q, box, m)
			}
			// with no repo host, repos add cannot run: the next steps above name the repo host to add
			if state.lacks(ext.RepoHostContract) {
				return nil, nil
			}
			d.offerRepos(ctx, q, box, tree, state, self)
			return nil, nil
		}
	}
	res.Next = state.next(res.hint, true, true)
	return res, nil
}

// send sends the tree to a temporary directory on box as one step: that directory.
func (d *deploy) send(ctx context.Context, q *cli.Env, box remote.Box, tree remote.Tree) (string, error) {
	fmt.Fprintf(sys.DetailsOf(q.Out), "abox %s (%s: %s)\n", tree.Version, tree.Label, sizeOf(tree))
	what := fmt.Sprintf("abox %s (%s)", tree.Version, render.Bytes(int64(len(tree.Data))))
	var dir string
	var err error
	q.Step("Sending "+what+" to "+box.Name, func() (bool, string) {
		if dir, err = d.client.Stage(ctx, q.Session, box, tree); err != nil {
			return false, "Could not send " + what + " to " + box.Name
		}
		return true, "Sent " + what + " to " + box.Name
	})
	return dir, err
}

// runInstaller runs the box's installer: over ssh -t it draws its own steps on the box's terminal (this one), and
// asks there; without one (--non-interactive) its steps come back as lines, its spinner drawn here (--client-term),
// its hints in this machine's form. -v reaches it either way.
func (d *deploy) runInstaller(ctx context.Context, e *cli.Env, req remote.Request) error {
	s := e.Session
	tty := req.Mode == remote.ModeInteractive
	if !tty {
		var done func()
		s, done = e.RelayHints(req.Box.Name, true)
		defer done()
	}
	global, shown, stop := e.ToBox(s, []string{"install"}, req.Box.Name, tty)
	defer stop()
	req.Args = append(append([]string(nil), req.Args...), global...)
	_, err := d.client.Exec(ctx, shown, req)
	return err
}

// boxRepos: the box's repository count, -1 when unknown.
func (d *deploy) boxRepos(ctx context.Context, e *cli.Env, box remote.Box) int {
	out, err := setupcli.Exec(ctx, d.client, e, e.Session, remote.Request{From: e, Box: box, Verb: []string{"repos", "list"}, Mode: remote.ModeDecode})
	if err != nil {
		return -1
	}
	var list struct {
		Repos *[]string `json:"repos"`
	}
	if json.Unmarshal(out.Stdout, &list) != nil || list.Repos == nil {
		return -1
	}
	return len(*list.Repos)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func reposLoop(ctx context.Context, e *cli.Env, ask sys.Prompter, self, hint string, args ...string) {
	first := true
	for {
		question := "Add a repository? [Y/n] "
		if !first {
			question = "Add another repository? [y/N] "
		}
		answer, err := ask.Ask(question)
		if err != nil {
			return
		}
		if !flow.Yes(answer, first) {
			fmt.Fprintf(e.Out, "Add one later with %srepos add\n", hint)
			return
		}
		first = false
		// the wizard asks on a terminal (cli.CanAsk): it gets this command's own, not its writers
		res, err := e.Runner.Run(ctx, sys.Cmd{Name: self, Args: args, Stdin: e.In, Stdout: e.TermOut, Stderr: e.TermErr})
		if err != nil || !res.OK() {
			fmt.Fprintf(e.Err, "abox: the repository was not added. Try again with %srepos add\n", hint)
		}
	}
}
