// Package repos holds `abox repos ...`: add, set and remove plan and apply through the box's repos.* operations.
package repos

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(listCommand(), addCommand(client), setCommand(), removeCommand(), candidatesCommand(), inspectCommand(), hostCommand())
}

// List: the configured repositories' slugs (repos) and each one's row (entries), as the web's Repositories tab shows
// them.
type List struct {
	Repos   []string    `json:"repos"`
	Entries []ListEntry `json:"entries"`
}

// ListEntry: a repository's row: its project ("" when none), base branch, whether it is enabled and its own harness
// ("" when none: its project's, else the default).
type ListEntry struct {
	Repo    string `json:"repo"`
	Project string `json:"project,omitempty"`
	Base    string `json:"base"`
	Enabled bool   `json:"enabled"`
	Harness string `json:"harness,omitempty"`
}

// Human: a table; its HARNESS column only when a repository names its own harness.
func (l *List) Human(w io.Writer, _ *render.Renderer) {
	if len(l.Entries) == 0 {
		return
	}
	harness := slices.ContainsFunc(l.Entries, func(r ListEntry) bool { return r.Harness != "" })
	tbl := render.Table{}
	head := []string{"REPO", "PROJECT", "BASE", "ENABLED"}
	if harness {
		head = append(head, "HARNESS")
	}
	tbl.Row(head...)
	for _, r := range l.Entries {
		row := []string{render.Safe(r.Repo), cmp.Or(render.Safe(r.Project), "-"), render.Safe(r.Base), "yes"}
		if !r.Enabled {
			row[3] = "no"
		}
		if harness {
			row = append(row, cmp.Or(render.Safe(r.Harness), "-"))
		}
		tbl.Row(row...)
	}
	_ = tbl.Write(w)
}

// listOf: c's repositories, in the file's order.
func listOf(c *box.Config) *List {
	l := &List{Repos: []string{}, Entries: []ListEntry{}}
	for _, r := range c.Repos {
		if r.Slug == "" {
			continue
		}
		e := ListEntry{Repo: r.Slug, Base: r.Base, Enabled: r.Enabled(), Harness: r.Harness}
		if p, ok := c.ProjectOf(r.Slug); ok {
			e.Project = p.Name
		}
		l.Repos = append(l.Repos, r.Slug)
		l.Entries = append(l.Entries, e)
	}
	return l
}

func listCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"repos", "list"},
		Summary: "list the repositories and their projects",
		Examples: []string{
			"abox repos list",
		},
		Where:  cli.OnBox,
		Remote: cli.RemotePassthrough,
	}, func(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		_, a, err := repoflow.Start(ctx, &e.Env, "no admin configuration at FILE. Run the installer first")
		if err != nil {
			return nil, err
		}
		doc, err := repoflow.ReadAdmin(&e.Env, a.File)
		if err != nil {
			return nil, err
		}
		return listOf(box.ConfigFrom(doc)), nil
	})
}

type (
	Added      = repoflow.Added
	Removed    = repoflow.Removed
	Candidates = repoflow.Candidates
	Inspected  = repoflow.Inspected
)

type addRequest struct {
	base           string
	setup, test    []string
	envFile        string
	secrets, plain []string
	yes            bool
	editOnly       bool // the wizard from a client: the entry written, applied after its values
}

func (r *addRequest) args(slug string) []string {
	args := []string{slug}
	if r.base != "" {
		args = append(args, "--base", r.base)
	}
	for _, c := range r.setup {
		args = append(args, "--setup", c)
	}
	for _, c := range r.test {
		args = append(args, "--test", c)
	}
	return args
}

func (r *addRequest) request() *repoflow.AddRequest {
	return &repoflow.AddRequest{Base: r.base, Setup: r.setup, Test: r.test}
}

// scripted: values given, which the scripted form sets before its apply.
func (r *addRequest) scripted() bool {
	return r.envFile != "" || len(r.secrets) > 0 || len(r.plain) > 0
}

func addCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"repos", "add"},
		Args:    "[OWNER/REPO]",
		Summary: "add a repository (a wizard without OWNER/REPO)",
		Long:    "The wizard proposes the branch, commands and values, and asks before it applies.",
		Examples: []string{
			"sudo abox repos add acme/api --test 'make test' --env-file .env --plain APP_MODE --yes",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *addRequest) {
		fs.StringVar(&r.base, "base", "", "the base `BRANCH` (default: the repository's own)")
		fs.Func("setup", "a setup `CMD` for a fresh clone (repeatable)", func(v string) error {
			r.setup = append(r.setup, v)
			return nil
		})
		fs.Func("test", "a test `CMD` gating each change (repeatable)", func(v string) error {
			r.test = append(r.test, v)
			return nil
		})
		fs.StringVar(&r.envFile, "env-file", "", "the dotenv `FILE` here for --secret and --plain")
		fs.Func("secret", "an --env-file variable sealed for its hosts, `NAME@HOST[,HOST]` (repeatable)", func(v string) error {
			r.secrets = append(r.secrets, v)
			return nil
		})
		fs.Func("plain", "an --env-file variable `NAME` as a plain value (repeatable)", func(v string) error {
			r.plain = append(r.plain, v)
			return nil
		})
		fs.BoolVar(&r.yes, "yes", false, "apply without asking, with the detected commands")
		fs.BoolVar(&r.editOnly, "edit-only", false, cli.HiddenFlag+"write the entry, not applied")
	}, func(ctx context.Context, e *cli.Env, r *addRequest, args []string) (cli.Result, error) {
		if len(args) == 0 {
			return runWizard(ctx, e, client)
		}
		if len(args) != 1 {
			return nil, flow.Usagef("repos add needs one repository, OWNER/REPO")
		}
		slug := args[0]
		if !box.ValidRepoSlug(slug) {
			return nil, flow.Usagef("%s is not a valid repository name. Write it as OWNER/REPO", slug)
		}
		if r.scripted() {
			q, done := e.Quiet()
			s, err := sideFor(q, client, "repos add")
			if err != nil {
				return nil, done(err)
			}
			res, err := scripted(ctx, q, s, slug, r)
			return res, done(err)
		}
		if e.BoxName != "" {
			// the client's form: the box's own `repos add` plans, asks and applies
			if client == nil {
				return nil, errors.New("this build cannot reach boxes")
			}
			return nil, forward(ctx, e, client, r.boxArgs(slug))
		}
		if r.editOnly {
			q, done := e.Quiet()
			res, err := repoflow.AddRepo(ctx, &q.Env, slug, r.request())
			if err == nil && res.Note() != "" {
				warn(q, res.Note())
			}
			return res, done(err)
		}
		return addPlanned(ctx, e, slug, r)
	})
}

// configured: the repositories of the admin's config to choose from, each with its base, whether the box serves it and
// its own limit of runs.
func configured(ctx context.Context, e *cli.Env) func() ([]ui.Item, error) {
	return func() ([]ui.Item, error) {
		_, a, err := repoflow.Start(ctx, &e.Env, "no admin configuration at FILE. Run the installer first")
		if err != nil {
			return nil, err
		}
		doc, err := repoflow.ReadAdmin(&e.Env, a.File)
		if err != nil {
			return nil, err
		}
		var items []ui.Item
		for _, r := range box.ConfigFrom(doc).Repos {
			if r.Slug == "" {
				continue
			}
			words := []string{"base " + r.Base, "enabled"}
			if !r.Enabled() {
				words[1] = "disabled"
			}
			if n, ok := r.MaxParallelRuns.Int(); ok {
				words = append(words, render.Count(n, "run")+" at once")
			}
			items = append(items, ui.Item{Name: r.Slug, Note: strings.Join(words, " · ")})
		}
		return items, nil
	}
}

func removeCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"repos", "remove"},
		Args:    "[OWNER/REPO]",
		Summary: "remove a repository from the configuration",
		Examples: []string{
			"abox repos remove acme/api",
		},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, func(fs *flag.FlagSet, yes *bool) {
		yesFlag(fs, yes)
	}, func(ctx context.Context, e *cli.Env, yes *bool, args []string) (cli.Result, error) {
		usage := flow.Usagef("repos remove needs one repository, OWNER/REPO")
		if len(args) > 1 || len(args) == 1 && args[0] == "" {
			return nil, usage
		}
		slug, err := cli.Need(ctx, e, args, 0, "repository", usage, configured(ctx, e))
		if err != nil {
			return nil, err
		}
		removed, err := repoflow.PreviewRemoveRepo(ctx, &e.Env, slug)
		if err != nil {
			return nil, err
		}
		stepArgs := func(step, digest string) any { return ops.RepoRemoveArgs{Slug: slug, Step: step, Digest: digest} }
		return opverb.ApplyResult(ctx, e, removed, opverb.Change{Verb: "repos remove", Op: "repos.remove", Args: stepArgs, Yes: *yes,
			Again: "repos remove " + slug + " --yes"})
	})
}

type setRequest struct {
	f                     box.RepoFields
	setup, test           []string
	setupGiven, testGiven bool
	yes                   bool
}

func setCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"repos", "set"},
		Args:    "[OWNER/REPO]",
		Summary: "change a repository's settings",
		Long:    "With no options, a terminal gets a form.",
		Examples: []string{
			"abox repos set acme/api --enabled false",
		},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, func(fs *flag.FlagSet, r *setRequest) {
		yesFlag(fs, &r.yes)
		fs.Func("base", "the base `BRANCH`", func(v string) error {
			r.f.Base = &v
			return nil
		})
		fs.Func("setup", "the setup `CMD` list (repeatable; '' clears it)", func(v string) error {
			r.setup, r.setupGiven = append(r.setup, v), true
			return nil
		})
		fs.Func("test", "the test `CMD` list (repeatable; '' clears it)", func(v string) error {
			r.test, r.testGiven = append(r.test, v), true
			return nil
		})
		fs.Func("enabled", "served by the box, `true|false`", func(v string) error {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return errors.New("--enabled takes true or false")
			}
			r.f.Enabled = &b
			return nil
		})
		fs.Func("timeout-min", "a run's limit in `MINUTES`", func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return errors.New("--timeout-min takes a whole number of minutes")
			}
			r.f.TimeoutMin = &n
			return nil
		})
		fs.Func("max-parallel-runs", "`N|none` runs at once (none: 1)", func(v string) error {
			n := 0
			if v != "none" {
				var err error
				if n, err = strconv.Atoi(v); err != nil || n < 1 {
					return errors.New("--max-parallel-runs takes a number from 1, or none")
				}
			}
			r.f.MaxParallelRuns = &n
			return nil
		})
		fs.Func("harness", "its harness `ID` ('' clears it)", func(v string) error {
			id, err := repoflow.HarnessFlag(v)
			r.f.Harness = &id
			return err
		})
		// agentd's five keys: default removes the key
		toggleFlag(fs, "new-thread-hint", "the new-issue hint, `true|false|default`", &r.f.NewThreadHint)
		toggleFlag(fs, "plan-first", "plan first, `true|false|default`", &r.f.PlanFirst)
		toggleFlag(fs, "keep-plan", "keep the plan, `true|false|default`", &r.f.KeepPlan)
		fs.Func("plan-folder", "the plans' folder, `PATH|default`", func(v string) error {
			if v == "" {
				return errors.New("--plan-folder takes a folder, or default")
			}
			if v == "default" {
				v = ""
			}
			r.f.PlanFolder = &v
			return nil
		})
		fs.Func("handoff-tokens", "hand off at `N|default`", func(v string) error {
			n := 0
			if v != "default" {
				var err error
				if n, err = strconv.Atoi(v); err != nil || n < 1 {
					return errors.New("--handoff-tokens takes a whole number of tokens, or default")
				}
			}
			r.f.HandoffTokens = &n
			return nil
		})
	}, func(ctx context.Context, e *cli.Env, r *setRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("repos set needs one repository, OWNER/REPO")
		if len(args) > 1 {
			return nil, usage
		}
		slug, err := cli.Need(ctx, e, args, 0, "repository", usage, configured(ctx, e))
		if err != nil {
			return nil, err
		}
		if !box.ValidRepoSlug(slug) {
			return nil, usage
		}
		if r.setupGiven {
			setup := repoflow.NonEmpty(r.setup)
			r.f.Setup = &setup
		}
		if r.testGiven {
			test := repoflow.NonEmpty(r.test)
			r.f.Test = &test
		}
		if r.f.Empty() {
			if !cli.CanAsk(e) {
				return nil, flow.Usagef("repos set needs at least one setting to change. Run abox repos set --help to see them")
			}
			if r.f, err = askFields(ctx, e, slug); err != nil {
				return nil, err
			}
			if r.f.Empty() {
				fmt.Fprintf(e.Out, "nothing changed. %s is as it was\n", slug)
				return nil, nil
			}
		}
		set, err := repoflow.PreviewSetRepo(ctx, &e.Env, slug, r.f)
		if err != nil {
			return nil, err
		}
		warnProjectLimits(ctx, e, slug, r.f)
		return opverb.ApplyResult(ctx, e, set, opverb.Change{Verb: "repos set", Op: "repos.set", Args: setArgs(slug, r.f), Yes: r.yes,
			Again: "repos set " + strings.Join(setWords(slug, r.f), " ") + " --yes"})
	})
}

// toggleFlag: a boolean key's flag, true, false or default (the key removed).
func toggleFlag(fs *flag.FlagSet, name, usage string, to **box.Toggle) {
	fs.Func(name, usage, func(v string) error {
		t := box.ToggleDefault
		if v != "default" {
			on, err := strconv.ParseBool(v)
			if err != nil {
				return fmt.Errorf("--%s takes true, false or default", name)
			}
			t = box.ToggleOff
			if on {
				t = box.ToggleOn
			}
		}
		*to = &t
		return nil
	})
}
