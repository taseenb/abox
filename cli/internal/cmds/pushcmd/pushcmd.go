// Package pushcmd is `abox push`: the person's work in a session folder pushed through the gateway.
package pushcmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(pushCommand(client))
	reg.AddGroup("Box", "push", false, cli.Group{Summary: "push your session's work"})
}

type request struct {
	title string
	pr    bool
}

func pushCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"push"},
		Args:    "[OWNER/REPO|PROJECT]",
		Summary: "push your session's work",
		Long: "Commits uncommitted work with the title, then pushes each repository. " +
			"Work on the default branch moves to abox/TITLE (abox/fix-the-login-page); " +
			"the default branch goes back to the remote's. " +
			"If a repository fails the access check, none is. " +
			"With no argument, abox pushes the one whose folder you are in, or the only one, or asks. " +
			"A refused push or draft exits 1.",
		Examples: []string{
			`abox push acme/web -m "Fix the login page" --pr`,
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.StringVar(&r.title, "m", "", "the commit's `TITLE` (asked when needed)")
		fs.StringVar(&r.title, "title", "", "the commit's `TITLE`, as -m")
		fs.BoolVar(&r.pr, "pr", false, "open a draft pull request for each pushed repository")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("push takes one repository or one project")
		}
		a := ops.SessionPushArgs{Title: strings.TrimSpace(r.title), PR: r.pr}
		if len(args) == 1 {
			a.Unit = args[0]
		}
		if e.BoxName != "" && client == nil {
			return nil, errors.New("this build cannot reach boxes")
		}
		person := e.BoxName == "" && e.IsRoot != nil && !e.IsRoot()
		var dev box.DevAccount
		if person {
			var err error
			if dev, err = isPerson(ctx, e); err != nil {
				return nil, err
			}
		} else if e.BoxName == "" {
			if err := e.Require(cli.NeedRoot|cli.NeedInstalled, "push"); err != nil {
				return nil, err
			}
		}
		if a.Unit == "" && !person {
			// no target: the picker on a terminal (the box's, over ssh -t, from a client), else the op's refusal
			if e.BoxName != "" && e.NoTerminalForBox(e.JSON) == "" {
				return nil, forward(ctx, e, client, r)
			}
			var err error
			if a.Unit, err = pickHere(ctx, e); err != nil {
				return nil, err
			}
		}
		push := func(a ops.SessionPushArgs) (*ops.SessionPushed, error) {
			switch {
			case e.BoxName != "":
				return fromClient(ctx, e, client, a)
			case person:
				return inSession(ctx, e, dev, a)
			}
			return onBox(ctx, e, a)
		}
		res, err := push(a)
		if titleNeeded(err) && a.Title == "" && cli.CanAsk(e) {
			if a.Title, err = askTitle(ctx, e); err != nil {
				return nil, err
			}
			res, err = push(a)
		}
		var oe *ops.Error
		if errors.As(err, &oe) && oe.Kind == ops.KindBadRequest {
			return nil, flow.Usagef("%s", oe.Detail)
		}
		if err != nil {
			return nil, err
		}
		for _, note := range res.Notes {
			e.Warnf("%s", note)
		}
		return &Pushed{SessionPushed: *res}, nil
	})
}

func titleNeeded(err error) bool {
	var oe *ops.Error
	return errors.As(err, &oe) && oe.Kind == ops.KindRefused && oe.Hint == ops.TitleNeeded
}

func askTitle(ctx context.Context, e *cli.Env) (string, error) {
	text := ""
	check := func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("enter a title")
		}
		return nil
	}
	if err := cli.Form(ctx, e, "Push", ui.Field{Label: "Title", TextInput: &text, Check: check,
		Placeholder: "what the uncommitted work does"}); err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
}

// pickHere asks which project or repository to push on this terminal, when the box has several (box.Config.UnitRows),
// each row with the session picker's note (cli.UnitNote: its folder's branch and changes); "" (the op then takes the
// only one, or refuses naming them) without a terminal or a configuration.
func pickHere(ctx context.Context, e *cli.Env) (string, error) {
	if e.BoxName != "" || !cli.CanAsk(e) {
		return "", nil
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return "", err
	}
	cfg := apply.ReadConfig(e.Session.FS, p.ConfigDeployed)
	if cfg == nil || len(cfg.UnitRows()) < 2 {
		return "", nil
	}
	account := noteAccount(ctx, e, p)
	return cli.PickUnit(ctx, e, cfg, "Which project or repository to push?", "push", func(ctx context.Context, u box.SessionUnit) string {
		return cli.UnitNote(ctx, e, account, u)
	})
}

// forward runs the box's abox push with no target over ssh -t on this terminal, as root: the box's picker asks, and
// the box writes the answer.
func forward(ctx context.Context, e *cli.Env, client *remote.Client, r *request) error {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return err
	}
	var args []string
	if r.title != "" {
		args = append(args, "-m", r.title)
	}
	if r.pr {
		args = append(args, "--pr")
	}
	_, err = client.Exec(ctx, e.Session, remote.Request{From: e, Box: b, Verb: []string{"push"}, Args: args,
		Mode: remote.ModeInteractive, Root: true})
	return flow.WithExitCode(err)
}

// onBox asks the operation here, as root.
func onBox(ctx context.Context, e *cli.Env, a ops.SessionPushArgs) (*ops.SessionPushed, error) {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	op := ops.Must("session.push")
	ctx, cancel := context.WithTimeout(ctx, op.Timeout)
	defer cancel()
	d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
	d.Env = &e.Env
	res, err := ops.Do(ctx, d, op, a)
	if err != nil {
		return nil, err
	}
	return res.(*ops.SessionPushed), nil
}

// fromClient asks the box's operation as root (`abox admin op session.push`), the request on its standard input; a
// refusal comes back as the operation's error (its kind and hint kept: the title is asked here).
func fromClient(ctx context.Context, e *cli.Env, client *remote.Client, a ops.SessionPushArgs) (*ops.SessionPushed, error) {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	res, err := opverb.BoxOp(ctx, e, client, b, []string{"session.push"}, a)
	var refused *ops.Error
	if errors.As(err, &refused) {
		return nil, &ops.Error{Kind: refused.Kind, Detail: clientWords(e, refused.Detail), Hint: refused.Hint}
	}
	if err != nil {
		return nil, err
	}
	var pushed ops.SessionPushed
	if len(res) == 0 || json.Unmarshal(res, &pushed) != nil {
		return nil, opverb.ErrBoxAnswer
	}
	for i := range pushed.Members {
		for j, l := range pushed.Members[i].Lines {
			pushed.Members[i].Lines[j] = clientWords(e, l)
		}
	}
	return &pushed, nil
}

// clientWords is the box's text with its `sudo abox VERB` hints in this machine's form, as other commands' are.
func clientWords(e *cli.Env, s string) string {
	return strings.ReplaceAll(s, "sudo abox ", e.BoxHint(e.BoxName))
}

// Pushed is the answer: the folders moved first, then a row per member, its repository, branch and link (or what happened instead), then git's
// lines of a refused push.
type Pushed struct {
	ops.SessionPushed
}

func (p *Pushed) Human(w io.Writer, _ *render.Renderer) {
	for _, l := range p.Moved {
		fmt.Fprintln(w, render.Line(l))
	}
	t := render.Table{}
	t.Row("REPO", "BRANCH", "LINK")
	var refused []string
	for _, m := range p.Members {
		last := m.Link
		if m.Result != ops.PushedResult && m.Draft == "" || last == "" {
			last = m.Result
		}
		if notes := notesOf(m); notes != "" {
			last += " (" + notes + ")"
		}
		branch := m.Branch
		if branch == "" {
			branch = "-"
		}
		t.Row(render.Line(m.Repo), render.Line(branch), render.Line(last))
		if m.Result == ops.RefusedResult || m.Result == ops.PushedResult && m.Link == "" || draftFailed(m) {
			for _, l := range m.Lines {
				refused = append(refused, fmt.Sprintf("%s: %s", m.Repo, l))
			}
		}
	}
	_ = t.Write(w)
	for _, l := range refused {
		fmt.Fprintln(w, render.Line(l))
	}
}

// notesOf is what the row adds to its link: the files committed now, the draft opened or already open.
func notesOf(m ops.MemberPushed) string {
	var notes []string
	if m.Committed == 1 {
		notes = append(notes, "committed 1 file")
	} else if m.Committed > 1 {
		notes = append(notes, fmt.Sprintf("committed %d files", m.Committed))
	}
	if m.Draft != "" {
		notes = append(notes, m.Draft)
	}
	return strings.Join(notes, ", ")
}

// ExitCode is 1 when a member's push was refused or its draft was not opened (the table and the JSON unchanged).
func (p *Pushed) ExitCode() int {
	for _, m := range p.Members {
		if m.Result == ops.RefusedResult || draftFailed(m) {
			return 1
		}
	}
	return 0
}

// draftFailed: pr asked a draft and the gateway did not open it (the host's own link may still be in LINK).
func draftFailed(m ops.MemberPushed) bool {
	for _, l := range m.Lines {
		if strings.HasPrefix(l, ops.DraftNotOpened) {
			return true
		}
	}
	return false
}
