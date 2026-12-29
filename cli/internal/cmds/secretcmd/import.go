package secretcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/ui"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

type importRequest struct {
	from         string
	only, except string
	dryRun, yes  bool
}

func importCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"secret", "import"},
		Args:    "[OWNER/REPO]",
		Summary: "import a repository's values from a dotenv file",
		Long: "Reads the file on this machine. For each variable, it suggests a secret with the catalog's hosts, a plain " +
			"value, or skipping it. abox never makes an unknown name plain on its own.",
		Examples: []string{
			"abox secret import acme/api --from .env --only STRIPE_SECRET_KEY --yes",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
		NoJSON:  true,
	}, func(fs *flag.FlagSet, r *importRequest) {
		fs.StringVar(&r.from, "from", "", "the dotenv `FILE` to read")
		fs.StringVar(&r.only, "only", "", "only these variables (`A,B`)")
		fs.StringVar(&r.except, "except", "", "all but these variables (`C,D`)")
		fs.BoolVar(&r.dryRun, "dry-run", false, "show the names and the suggestions; send nothing")
		fs.BoolVar(&r.yes, "yes", false, "take the suggestions without asking")
	}, func(ctx context.Context, e *cli.Env, r *importRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("secret import needs a repository, OWNER/REPO, and --from FILE")
		if len(args) > 1 || r.from == "" || len(args) == 0 && !cli.CanAsk(e) {
			return nil, usage
		}
		if len(args) == 1 && !box.ValidRepoSlug(args[0]) {
			return nil, flow.Usagef("%q is not a valid repository name. Write it as OWNER/REPO", args[0])
		}
		var send sender
		if !r.dryRun {
			var err error
			if send, err = senderFor(e, client, "secret import"); err != nil {
				return nil, err
			}
		}
		entries, err := sys.ReadDotenv(e.FS, r.from)
		if err != nil {
			return nil, err
		}
		defer func() {
			for _, x := range entries {
				x.Value.Destroy()
			}
		}()
		entries, err = repoflow.Filter(entries, r.only, r.except)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 {
			return nil, fmt.Errorf("%s has no variable to import", r.from)
		}
		slug, err := cli.Need(ctx, e, args, 0, "repository", usage, func() ([]ui.Item, error) {
			l, err := listOf(ctx, e, client)
			if err != nil {
				return nil, err
			}
			return repoItems(l, false), nil
		})
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(e.Out, "%s: %d variable(s) for %s\n", r.from, len(entries), slug)
		var specs []spec
		var values []secret.Secret
		if cli.CanAsk(e) && !r.yes && !r.dryRun {
			specs, values, err = tick(ctx, e, entries)
		} else {
			specs, values, err = repoflow.Choose(e.Prompt, e.Out, e.Err, entries, r.yes, r.dryRun)
		}
		if err != nil {
			return nil, err
		}
		if r.dryRun {
			fmt.Fprintln(e.Out, "dry run: nothing was sent")
			return nil, nil
		}
		if len(specs) == 0 {
			fmt.Fprintln(e.Out, "nothing to import")
			return nil, nil
		}
		for i, sp := range specs {
			if bad := checkSpec(sp, values[i], nil); len(bad) > 0 {
				return nil, errors.New(strings.Join(bad, "\nabox: ") + "\nabox: nothing was sent")
			}
		}
		return nil, send(ctx, slug, specs, values)
	})
}

// suggestions: each variable's suggestion (repoflow.Suggest), a name given twice skipped once for all its lines.
func suggestions(entries []sys.DotenvEntry) []repoflow.Suggestion {
	twice := repoflow.Repeated(entries)
	said := map[string]bool{}
	var out []repoflow.Suggestion
	for _, x := range entries {
		s := repoflow.Suggest(x)
		if why, ok := twice[x.Name]; ok && x.Problem == "" {
			if said[x.Name] {
				continue
			}
			said[x.Name] = true
			s.Class, s.Hosts, s.Why, s.Hard = repoflow.ClassSkip, nil, why, true
		}
		out = append(out, s)
	}
	return out
}

// tick chooses on a terminal: each variable's suggestion said, then a checklist of those that may go (the ones abox
// would import ticked; one it does not know left unticked: abox never makes it plain on its own), then how to import
// each ticked one abox has no class for (classify).
func tick(ctx context.Context, e *cli.Env, entries []sys.DotenvEntry) ([]spec, []secret.Secret, error) {
	all := suggestions(entries)
	var names, ticked []string
	for _, s := range all {
		if s.Unknown() {
			s.Why = repoflow.WhyUnknown
		}
		fmt.Fprintf(e.Out, "  %s\n", repoflow.Describe(s))
		if !s.Hard {
			names = append(names, s.Entry.Name)
			if s.Class != repoflow.ClassSkip {
				ticked = append(ticked, s.Entry.Name)
			}
		}
	}
	if len(names) == 0 {
		return nil, nil, nil
	}
	if err := cli.Form(ctx, e, "Import which variables?", ui.Field{Label: "Variables", Checklist: &ticked, Options: names}); err != nil {
		return nil, nil, err
	}
	var unknown []*repoflow.Suggestion
	for i := range all {
		switch s := &all[i]; {
		case s.Hard || !slices.Contains(ticked, s.Entry.Name):
			s.Class = repoflow.ClassSkip
		case s.Class == repoflow.ClassSkip:
			unknown = append(unknown, s)
		}
	}
	if err := classify(ctx, e, unknown); err != nil {
		return nil, nil, err
	}
	var specs []spec
	var values []secret.Secret
	for _, s := range all {
		if s.Class != repoflow.ClassSkip {
			specs = append(specs, spec{Name: s.Entry.Name, Class: s.Class, Hosts: s.Hosts})
			values = append(values, s.Entry.Value)
		}
	}
	return specs, values, nil
}

// classify asks in one form how to import each of unknown, variables the admin ticked that abox has no class for: a
// secret (and its hosts) or a plain value, a secret first when the variable looks like one. Each answer sets its
// suggestion; one that cannot work is skipped, and said.
func classify(ctx context.Context, e *cli.Env, unknown []*repoflow.Suggestion) error {
	if len(unknown) == 0 {
		return nil
	}
	answers := make([]*classAnswer, len(unknown))
	var fields []ui.Field
	for i, s := range unknown {
		a := &classAnswer{s: s, class: box.ClassPlain}
		if s.Entry.LooksSecret || repoflow.SecretName(s.Entry.Name) {
			a.class = box.ClassSecret
		}
		answers[i] = a
		fields = append(fields, ui.Field{Label: s.Entry.Name, Radio: &a.class, Options: []string{box.ClassSecret, box.ClassPlain}},
			ui.Field{Label: s.Entry.Name + " hosts", TextInput: &a.hosts, Placeholder: "a secret's: api.example.com, *.example.net",
				Check: func(text string) error { _, err := hostList(text); return err }})
	}
	if err := cli.Form(ctx, e, "How to import the variables abox does not know", fields...); err != nil {
		return err
	}
	for _, a := range answers {
		a.settle(e)
	}
	return nil
}

// classAnswer: how the admin imports a variable abox does not know: plain, or a secret sent to hosts.
type classAnswer struct {
	s            *repoflow.Suggestion
	class, hosts string
}

// settle sets the suggestion to the answer; one that cannot work is skipped, and said.
func (a *classAnswer) settle(e *cli.Env) {
	name := a.s.Entry.Name
	a.s.Class = repoflow.ClassSkip
	if a.class == box.ClassPlain {
		if p := box.PlainValueProblem(sys.PlainText(a.s.Entry.Value)); p != "" {
			fmt.Fprintf(e.Err, "abox: %s is skipped, because it cannot be a plain value: %s\n", name, p)
			return
		}
		a.s.Class, a.s.Hosts = box.ClassPlain, nil
		return
	}
	hosts, _ := hostList(a.hosts)
	if len(hosts) == 0 {
		fmt.Fprintf(e.Err, "abox: %s is skipped, because a secret needs the hosts that its value is sent to\n", name)
		return
	}
	a.s.Class, a.s.Hosts = box.ClassSecret, hosts
}

// hostList: the comma-separated hosts of text, each a host a secret may be sent to.
func hostList(text string) ([]string, error) {
	var hosts []string
	for _, h := range strings.Split(text, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if p := box.NewHostProblem(h); p != "" {
			return nil, errors.New(p)
		}
		hosts = append(hosts, h)
	}
	return hosts, nil
}
