package opverb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/remote"
)

// ErrBoxAnswer: the box answered an operation with something else than an answer, or with no result where one is due.
var ErrBoxAnswer = errors.New("the box's answer is not what this client expects. Run abox update to bring both to the same release")

// BoxOp runs an operation of the box from a client, as root (`abox admin op WORDS`: the operation's name, after its
// flags), args on its standard input, never on its command line: the result's JSON (nil when it has none) or, as an
// *ops.Error, the operation's own words. What ssh, sudo or the box said instead comes back as it is.
func BoxOp(ctx context.Context, e *cli.Env, client *remote.Client, b remote.Box, words []string, args any) (json.RawMessage, error) {
	line, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	defer clear(line)
	out, err := client.Exec(ctx, e.Session, remote.Request{From: e, Box: b, Verb: []string{"admin", "op"}, Args: words,
		Mode: remote.ModeCapture, Root: true, Stdin: bytes.NewReader(append(line, '\n')), StdinApart: true})
	stdout := out.Stdout
	var failed *remote.RemoteError
	if errors.As(err, &failed) {
		stdout = failed.Stdout
	}
	var answer struct {
		OK     bool             `json:"ok"`
		Result json.RawMessage  `json:"result"`
		Error  *ops.AnswerError `json:"error"`
	}
	switch {
	case json.Unmarshal(bytes.TrimSpace(stdout), &answer) != nil || !answer.OK && answer.Error == nil:
		if err != nil {
			return nil, err
		}
		return nil, ErrBoxAnswer
	case !answer.OK:
		return nil, &ops.Error{Kind: answer.Error.Kind, Detail: answer.Error.Detail, Hint: answer.Error.Hint}
	}
	if string(answer.Result) == "null" {
		return nil, nil
	}
	return answer.Result, nil
}

// BoxAnswer runs a verb of the box that answers in JSON, as req asks it, and decodes its answer; a failure ends the
// command with the box's exit code.
func BoxAnswer[T any](ctx context.Context, e *cli.Env, client *remote.Client, req remote.Request) (*T, error) {
	req.Mode = remote.ModeDecode
	out, err := client.Exec(ctx, e.Session, req)
	if err != nil {
		return nil, flow.WithExitCode(err)
	}
	var answer T
	if err := json.Unmarshal(out.Stdout, &answer); err != nil {
		return nil, fmt.Errorf("the box's answer to `abox %s` is not what this client expects: %w", strings.Join(req.Verb, " "), err)
	}
	return &answer, nil
}
