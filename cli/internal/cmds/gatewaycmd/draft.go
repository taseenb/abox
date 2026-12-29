package gatewaycmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/gateway"
	"github.com/taseenb/abox/cli/internal/render"
)

// RegisterDraft adds the hidden `abox gateway draft`, which session.push runs as the person's account.
func RegisterDraft(reg *cli.Registry) {
	reg.Add(draftCommand())
}

type draftRequest struct {
	slug, head, title string
}

const draftBodyMax = 64 << 10

// DraftExisting is the second line of `abox gateway draft` when the draft was already open.
const DraftExisting = "existing"

// gatewayBase is the gateway's address; a test's server stands in.
var gatewayBase = func() string { return gateway.BoxCaller("", nil).Base }

// draftCommand is `abox gateway draft`: a draft change of the pushed branch through the gateway, the body read from
// its standard input, the secret from the account's own ~/.git-credentials (never an argument); it prints the URL, then
// "existing" on a second line when the draft was already open.
func draftCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"gateway", "draft"},
		Summary: "(run by abox push as the person's account) open a draft change through the gateway",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(fs *flag.FlagSet, r *draftRequest) {
		fs.StringVar(&r.slug, "slug", "", "the repository `OWNER/REPO`")
		fs.StringVar(&r.head, "head", "", "the pushed `BRANCH`")
		fs.StringVar(&r.title, "title", "", "the draft's `TITLE`")
	}, func(ctx context.Context, e *cli.Env, r *draftRequest, args []string) (cli.Result, error) {
		if len(args) != 0 || r.slug == "" || r.head == "" || strings.TrimSpace(r.title) == "" {
			return nil, flow.Usagef("gateway draft takes --slug, --head and --title, the body on its standard input")
		}
		user, home := e.Getenv("USER"), e.Getenv("HOME")
		data, err := e.FS.ReadFile(filepath.Join(home, box.GatewayCredentialsFile))
		if err != nil {
			return nil, errors.New("the person's account has no gateway secret. Run sudo abox upgrade to make it again")
		}
		secret, ok := box.GatewaySecretIn(data, user)
		if !ok {
			return nil, errors.New("the person's " + box.GatewayCredentialsFile + " holds no gateway secret. Run sudo abox upgrade to make it again")
		}
		body, err := io.ReadAll(io.LimitReader(e.In, draftBodyMax+1))
		if err != nil || len(body) > draftBodyMax {
			return nil, errors.New("the draft's body is unreadable or longer than 64 KiB")
		}
		caller := gateway.Caller{Base: gatewayBase(), User: user, Secret: secret}
		answer, err := caller.Draft(ctx, gateway.DraftRequest{Slug: r.slug, Head: r.head, Title: r.title, Body: string(body)})
		if err != nil {
			return nil, err
		}
		fmt.Fprintln(e.Out, render.Line(answer.URL))
		if answer.Existing {
			fmt.Fprintln(e.Out, DraftExisting)
		}
		return nil, nil
	})
}
