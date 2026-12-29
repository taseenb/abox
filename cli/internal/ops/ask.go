package ops

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/mask"
)

// abox.ask_stream: a question about abox and this box, answered by the box's harness with the abox agent's model, from a
// context of abox's skills and the box's allow-listed facts (cli/internal/ask). A value in the question that looks like
// a key is masked first (mask.Question; the CLI and the web mask before sending, this masks again: the web's question,
// an older client's). It reads and writes nothing but its audit line (the model, the cost, how many values were masked;
// never the question, the context or the answer). Its spend is not counted in the run budgets (agentd counts the runs'
// only). The answer is sent as it comes: masked by the box however the harness cuts it, and cut at 64 KiB
// (ask.Harness.Answer).

// AskTimeout: the context, the harness's bound (ask.HarnessWait) and the audit line.
const AskTimeout = 300 * time.Second

func init() {
	// the answer as it comes, asked by the web with a POST: a GET /api/stream would carry the
	// question in its query and ask again on each reconnect
	register(&Op{Name: "abox.ask_stream", Root: true, Timeout: AskTimeout, NoPage: true, Body: true, Decode: strict[AskArgs],
		Stream: streamed(aboxAskStream)})
}

// AskAnswer is the operation's answer: the harness's (the text, the model that answered, its cost or that it is
// unpriced), Masked, the values that looked like a key masked in the question here (the client adds its own count), and
// Proposals, the changes the text proposes (Proposals, read from the box's masked text; offered, never
// applied here).
// AskClient: the facts of the machine a question comes from. AskQuestionMax: a question's characters.
type (
	AskAnswer struct {
		ask.Answer
		Masked    int        `json:"masked,omitempty"`
		Proposals []Proposal `json:"proposals,omitempty"`
	}
	AskClient = ask.Client
)

const AskQuestionMax = ask.QuestionMax

// AskArgs: the question; Ext: the extension developer's skill in its context whatever its words; Model: a model for
// this question (else models.abox, else models.default); Client: the facts of the machine it comes from.
type AskArgs struct {
	Question string      `json:"question"`
	Ext      bool        `json:"ext,omitempty"`
	Model    string      `json:"model,omitempty"`
	Client   *ask.Client `json:"client,omitempty"`
}

// AskEvent is abox.ask_stream's event: a piece of the answer's text as it comes, masked by the box (ask.Pieces), then
// the answer (its text the pieces whole, trimmed).
type AskEvent struct {
	Delta  string     `json:"delta,omitempty"`
	Answer *AskAnswer `json:"answer,omitempty"`
}

// askDial reaches the harness's socket: nil is the system's (a test's stand-in).
var askDial func(ctx context.Context, network, addr string) (net.Conn, error)

// aboxAskStream sends the answer's pieces as they come (ask.Harness.Answer: by the harness's ask_stream,
// else by its ask), then the answer. A piece that cannot be written (its peer went) ends ctx (HandleStream's emit):
// the harness's request closes, and the question is cancelled.
func aboxAskStream(ctx context.Context, d Deps, a AskArgs, emit func(any) error) error {
	res, err := asked(ctx, d, a, func(h ask.Harness, ctx context.Context, req ask.Request) (ask.Answer, error) {
		return h.Answer(ctx, req, func(piece string) { _ = emit(AskEvent{Delta: piece}) })
	})
	if err != nil {
		return err
	}
	return emit(AskEvent{Answer: res})
}

// asked prepares the question (its checks, its mask, its model, its context), asks the box's harness by askBy,
// and writes the audit line, whatever the outcome.
func asked(ctx context.Context, d Deps, a AskArgs, askBy func(ask.Harness, context.Context, ask.Request) (ask.Answer, error)) (*AskAnswer, error) {
	start := d.S.Now()
	model := ""
	masked := 0
	res, err := func() (*AskAnswer, error) {
		if err := checkAsk(a); err != nil {
			return nil, err
		}
		a.Question, masked = mask.Question(a.Question)
		cfg := apply.ReadConfig(d.S.FS, d.P.ConfigDeployed)
		if model = a.Model; model == "" {
			model = cfg.Models.AskModel()
		}
		if model == "" {
			return nil, &Error{Kind: KindRefused, Detail: "no model is set for abox ask. Run sudo abox model set abox PROVIDER/MODEL to choose one.",
				Hint: "Choose a model for abox ask on the Models page in Settings."}
		}
		m := apply.ActiveHarnessManifest(d.S.FS, d.P)
		if m == nil || m.HarnessProfile() == nil {
			cat, _ := apply.Catalog(d.S.FS, d.P.Tree, d.P)
			return nil, Refused("%s.", ext.NoHarness(cat, " to answer the question"))
		}
		text, err := ask.Build(ask.Inputs{Ctx: ctx, S: d.S, P: d.P, Question: a.Question, Ext: a.Ext, Client: a.Client,
			Web: d.Actor.Via == ViaWeb})
		if err != nil {
			return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
		}
		h := ask.HarnessOf(d.S.FS, d.P, m.ID)
		h.Revision, h.Dial = m.Provides[ext.HarnessContract].RevisionOf(), askDial
		answer, err := askBy(h, ctx, ask.Request{Question: a.Question, Context: text, Model: model, Chosen: a.Model != ""})
		var refusal *ask.Refusal
		switch {
		case errors.Is(err, context.Canceled):
			// its caller went (a Ctrl-C, the web's cancel): the harness saw its request close and ended the turn
			return nil, &Error{Kind: KindCancelled, Detail: "the question was cancelled", Err: err}
		case errors.As(err, &refusal):
			return nil, &Error{Kind: KindRefused, Detail: err.Error(), Err: err}
		case err != nil:
			return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
		}
		boxName := ""
		if a.Client != nil {
			boxName = a.Client.Box
		}
		return &AskAnswer{Answer: answer, Masked: masked, Proposals: Proposals(answer.Text, boxName)}, nil
	}()
	auditAsk(ctx, d, model, masked, res, err, d.S.Now().Sub(start))
	return res, err
}

// checkAsk: a question of 1 to ask.QuestionMax characters, a model reference when one is given, a client of plain
// words; a refusal never quotes the question.
func checkAsk(a AskArgs) error {
	switch {
	case strings.TrimSpace(a.Question) == "":
		return BadRequest("the question is empty")
	case utf8.RuneCountInString(a.Question) > ask.QuestionMax:
		return BadRequest("the question is over %d characters. Ask a shorter one", ask.QuestionMax)
	case a.Model != "" && !box.ValidModelRef(a.Model):
		return BadRequest("model is not a model reference. Use provider/model or provider/model#variant")
	}
	if err := a.Client.Check(); err != nil {
		return BadRequest("%v", err)
	}
	return nil
}

// auditAsk writes the ask's line, whatever its outcome: its model, the answer's cost or that
// it is unpriced, how many values that looked like a key were masked here (a count, never a value), and how many changes
// the answer proposes (a count, never a command).
func auditAsk(ctx context.Context, d Deps, model string, masked int, res *AskAnswer, err error, took time.Duration) {
	fields := map[string]any{}
	if model != "" {
		fields["model"] = model
	}
	if masked > 0 {
		fields["masked"] = masked
	}
	if res != nil {
		fields["model"], fields["cost_usd"], fields["unpriced"] = res.Model, res.CostUSD, res.Unpriced
		if n := len(res.Proposals); n > 0 {
			fields["proposals"] = n
		}
	}
	op := &Op{Name: "abox.ask_stream", AuditArgs: func(any) map[string]any { return fields }}
	if aerr := Audit(context.WithoutCancel(ctx), d, op, fields, err, took); aerr != nil {
		d.warn("the audit trail %s was not written: %v", AuditPath(d.P), aerr)
	}
}
