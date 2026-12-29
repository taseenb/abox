// Package askcmd registers `abox ask`: a question about abox and this box, answered by the box's harness with the abox
// agent's model (the root operation abox.ask_stream, cli/internal/ops/ask.go), drawn as it comes: on a terminal each
// Markdown block once the next begins, without one the text as it comes, under --json the answer at the end.
package askcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Register adds abox ask; pull brings a client's copy of the box's config.json up to date after a proposal applied.
func Register(reg *cli.Registry, client *remote.Client, pull Pull) {
	reg.Add(askCommand(client, pull))
	reg.AddGroup("Box", "ask", true, cli.Group{Summary: "ask abox a question about abox or this box",
		About: "abox ask answers a question about abox and this box, with the box's harness and the abox agent's model."})
}

type request struct {
	ext   bool
	model string
}

// widthMax: the answer is wrapped at the terminal's width, at most this many columns.
const widthMax = 100

func askCommand(client *remote.Client, pull Pull) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ask"},
		Args:    "[QUESTION...]",
		Summary: "ask abox a question about abox or this box",
		Long: "The box's harness answers from abox's skill and this box's facts, never its secrets. A value that looks " +
			"like a key is masked.",
		Examples: []string{
			`abox -b prod ask --model acme/acme-pro "why does no run start?"`,
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.ext, "ext", false, "also give the model the extension developer's skill")
		fs.StringVar(&r.model, "model", "", "answer with the model `REF` (provider/model or provider/model#variant)")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		// what refuses the question anyway refuses it before the form asks for it
		if r.model != "" && !box.ValidModelRef(r.model) {
			return nil, flow.Usagef("--model takes a model reference, such as provider/model or provider/model#variant")
		}
		if e.BoxName != "" && client == nil {
			return nil, errors.New("this build cannot reach boxes")
		}
		if e.BoxName == "" {
			if err := e.Require(cli.NeedRoot|cli.NeedInstalled, "ask"); err != nil {
				return nil, err
			}
		}
		question, err := questionOf(ctx, e, args)
		if err != nil {
			return nil, err
		}
		// a pasted key never leaves this machine (the box's operation masks again)
		question, masked := mask.Question(question)
		a := ops.AskArgs{Question: question, Ext: r.ext, Model: r.model}
		if e.BoxName != "" {
			a.Client = clientOf(e, client)
			res, err := asking(e, masked, func(q *cli.Env, piece func(string)) (*ops.AskAnswer, error) {
				return fromClient(ctx, q, client, a, piece)
			})
			return proposed(ctx, e, res, err, func() proposer { return clientProposer(ctx, e, client, pull) })
		}
		res, err := asking(e, masked, func(q *cli.Env, piece func(string)) (*ops.AskAnswer, error) { return onBox(ctx, q, a, piece) })
		return proposed(ctx, e, res, err, onBoxProposer)
	})
}

// proposed: an answer with proposals (and not --json) is drawn here, then they are offered (offer); else res as it is.
func proposed(ctx context.Context, e *cli.Env, res *Answered, err error, pr func() proposer) (cli.Result, error) {
	if err != nil || res == nil {
		return nil, err
	}
	if e.JSON || len(res.Proposals) == 0 {
		return res, nil
	}
	var buf bytes.Buffer
	w, p := e.PaintOut()
	res.Paint(&buf, e.Render, p)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return nil, err
	}
	return nil, offer(ctx, e, pr(), res.Proposals)
}

// questionOf: the words joined; none on a terminal: asked in a one-field form; none without one: the usage error.
func questionOf(ctx context.Context, e *cli.Env, args []string) (string, error) {
	question := strings.TrimSpace(strings.Join(args, " "))
	if question == "" && cli.CanAsk(e) {
		text := ""
		check := func(s string) error {
			switch {
			case strings.TrimSpace(s) == "":
				return errors.New("enter a question")
			case utf8.RuneCountInString(s) > ops.AskQuestionMax:
				return fmt.Errorf("use at most %d characters", ops.AskQuestionMax)
			}
			return nil
		}
		if err := cli.Form(ctx, e, "Ask abox", ui.Field{Label: "Question", TextInput: &text, Check: check,
			Placeholder: "how do I add a repository?"}); err != nil {
			return "", err
		}
		question = strings.TrimSpace(text)
	}
	switch {
	case question == "":
		return "", flow.Usagef(`ask takes a question. For example, abox ask "how do I add a repository?"`)
	case utf8.RuneCountInString(question) > ops.AskQuestionMax:
		return "", flow.Usagef("the question is longer than %d characters. Ask a shorter one", ops.AskQuestionMax)
	}
	return question, nil
}

// clientOf: this machine's facts for the box's context: its abox, its system, its boxes and the box asked.
func clientOf(e *cli.Env, client *remote.Client) *ops.AskClient {
	c := &ops.AskClient{Version: buildinfo.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, Box: e.BoxName}
	if boxes, err := client.Boxes(); err == nil {
		for _, b := range boxes {
			if one := (&ops.AskClient{Box: b.Name}); one.Check() == nil && len(c.Boxes) < 64 {
				c.Boxes = append(c.Boxes, b.Name)
			}
		}
	}
	if c.Check() != nil { // a word this client cannot send plain: none of its facts
		return &ops.AskClient{Box: e.BoxName}
	}
	return c
}

// asking runs ask under a spinner, "Asking abox", that leaves no line, its answer drawn as it comes (drawing) from the
// first piece, which ends the spinner; a failure is one ✗ line with the error and the next command (under --json: the
// error). masked: the values masked here, added to the box's own count.
func asking(e *cli.Env, masked int, run func(q *cli.Env, piece func(string)) (*ops.AskAnswer, error)) (*Answered, error) {
	q, done := e.Quiet()
	end := q.Progress.Start("Asking abox")
	waiting := true
	stop := func(ok bool, words string) {
		if waiting {
			waiting = false
			end(ok, words)
		} else if !ok && words != "" {
			// the spinner ended at the first piece: the failure is a line of its own
			q.Progress.Start("Asking abox")(false, words)
		}
	}
	width := widthMax
	if e.Width != nil {
		if w := e.Width(); w > 0 && w < width {
			width = w
		}
	}
	d := newDrawing(e, width, func() { stop(true, "") })
	answer, err := run(q, d.piece)
	if code, ok := remote.ExitCodeOf(err); errors.Is(err, context.Canceled) || ok && code == 130 {
		d.cut()
		stop(false, "")
		return nil, done(&flow.ExitError{Code: 130, Err: errors.New("cancelled")})
	}
	if err != nil {
		d.cut()
		if e.JSON {
			stop(false, "")
			return nil, done(err)
		}
		stop(false, plainError(err))
		return nil, done(flow.Exit(1))
	}
	d.end()
	stop(true, "")
	if err := done(nil); err != nil {
		return nil, err
	}
	answer.Masked += masked
	return &Answered{AskAnswer: *answer, width: width, drawn: d.on}, nil
}

// plainError: the operation's own words (its detail), else the error's.
func plainError(err error) string {
	var oe *ops.Error
	if errors.As(err, &oe) && oe.Detail != "" {
		return oe.Detail
	}
	return err.Error()
}

// onBox asks the operation here, as root, each piece of the answer given to piece as it comes.
func onBox(ctx context.Context, e *cli.Env, a ops.AskArgs, piece func(string)) (*ops.AskAnswer, error) {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	op := ops.Must("abox.ask_stream")
	d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
	d.Env = &e.Env
	var answer *ops.AskAnswer
	err = ops.DoStream(ctx, d, op, a, func(event any) error {
		if ev, ok := event.(ops.AskEvent); ok {
			if ev.Answer != nil {
				answer = ev.Answer
			} else {
				piece(ev.Delta)
			}
		}
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	case answer == nil:
		return nil, errors.New("the question ended without its answer")
	}
	return answer, nil
}

// fromClient asks the box's operation as root (`abox admin op abox.ask_stream`), the request on its standard input,
// never on its command line; its lines come back as they are written (an event, a beat, the final line), each piece of
// the answer given to piece.
func fromClient(ctx context.Context, e *cli.Env, client *remote.Client, a ops.AskArgs, piece func(string)) (*ops.AskAnswer, error) {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	line, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	lines := &eventLines{piece: piece}
	err = client.Stream(ctx, e.Session, remote.Request{From: e, Box: b, Verb: []string{"admin", "op"}, Args: []string{"abox.ask_stream"},
		Root: true, Stdin: bytes.NewReader(append(line, '\n')), StdinApart: true}, lines)
	lines.flush()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return lines.result(err)
}

// Answered is the answer: its text rendered for the terminal, then, after a blank line, the model and the cost or
// "unpriced", and what was masked in the question.
type Answered struct {
	ops.AskAnswer
	width int
	drawn bool // its text was drawn as it came
}

func (a *Answered) Human(w io.Writer, _ *render.Renderer) { a.write(w, ui.Paint{Plain: true}) }

func (a *Answered) Paint(w io.Writer, _ *render.Renderer, p ui.Paint) { a.write(w, p) }

func (a *Answered) write(w io.Writer, p ui.Paint) {
	if !a.drawn {
		_ = ui.Markdown(w, a.Text, a.width, !p.Plain)
	}
	cost := "unpriced"
	if !a.Unpriced {
		cost = fmt.Sprintf("$%.4f", a.CostUSD)
	}
	fmt.Fprintln(w, "\n"+p.Muted("model "+render.Line(a.Model)+" · "+cost))
	if a.Masked > 0 {
		fmt.Fprintln(w, p.Muted(maskedLine(a.Masked)))
	}
}

// maskedLine says how many values that looked like a key were masked in the question (the web's answer says the same).
func maskedLine(n int) string {
	if n == 1 {
		return "1 value that looked like a key was masked before it was sent."
	}
	return fmt.Sprintf("%d values that looked like keys were masked before they were sent.", n)
}
