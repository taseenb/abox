package repos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// The wizard asks on its own terminal (a client's, for a client-run `repos add`) and drives the box through a side: in
// process, or a client's root requests. It runs quiet (cli.Env.Quiet): what the user reads to answer stays visible
// (the repository's notes, the plan); the changes are steps whose logs are the details.

// RepoAdded: what `repos add` did beyond the entry (the wizard, or the scripted form): its values, and the apply.
type RepoAdded struct {
	Slug    string `json:"slug"`
	Values  int    `json:"values"`
	Applied bool   `json:"applied"`
}

func (a *RepoAdded) Human(w io.Writer, _ *render.Renderer) {
	what := a.Slug
	if a.Values > 0 {
		what += " with " + render.Count(a.Values, "value")
	}
	if a.Applied {
		fmt.Fprintf(w, "added %s and applied the configuration\n", what)
		return
	}
	fmt.Fprintf(w, "added %s\n", what)
}

func runWizard(ctx context.Context, e *cli.Env, client *remote.Client) (cli.Result, error) {
	if !cli.CanAsk(e) {
		return nil, flow.Usagef("repos add needs one repository, OWNER/REPO, because there is no terminal to ask on")
	}
	q, done := e.Quiet()
	s, err := sideFor(q, client, "repos add (the wizard)")
	if err != nil {
		return nil, done(err)
	}
	res, err := wizard(ctx, q, s, asksOf(q))
	return res, done(err)
}

// The values' sources the wizard offers.
const (
	valuesNone = "none"
	valuesFile = "from an env file"
	valuesKeys = "typed one by one"
)

func wizard(ctx context.Context, e *cli.Env, s side, ask asks) (cli.Result, error) {
	var cands *Candidates
	err := opverb.Waiting(e, "Listing the repositories the box's repo host sees", func() (err error) {
		cands, err = s.candidates(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	// what the listing could not read (a failed App installation) comes first
	for _, n := range cands.Notes {
		warn(e, "note: "+n)
	}
	if len(cands.Repos) == 0 && !cands.Truncated {
		return nil, errors.New("the box's repo host credential sees no repository it can work on")
	}
	pick, err := pickRepository(ctx, ask, cands)
	if err != nil {
		return nil, err
	}
	var in *Inspected
	err = opverb.Waiting(e, "Reading "+pick.Slug+"'s files", func() (err error) {
		in, err = s.inspect(ctx, pick.Slug)
		return err
	})
	if err != nil {
		return nil, err
	}
	about(e, pick.Slug, in)
	req := &addRequest{base: in.Base}
	setup, test, values := strings.Join(in.Proposal.Setup, " && "), strings.Join(in.Proposal.Test, " && "), valuesNone
	err = ask.form(ctx, pick.Slug,
		ui.Field{Label: "Base branch", TextInput: &req.base, Check: checkBranch},
		ui.Field{Label: "Setup commands", TextInput: &setup, Placeholder: "none"},
		ui.Field{Label: "Test commands", TextInput: &test, Placeholder: "none"},
		ui.Field{Label: "Values", Radio: &values, Options: []string{valuesNone, valuesFile, valuesKeys}})
	if err != nil {
		return nil, err
	}
	req.base = strings.TrimSpace(req.base)
	req.setup, req.test = commandsOf(setup, in.Proposal.Setup), commandsOf(test, in.Proposal.Test)
	specs, secrets, err := askValues(ctx, e, ask, pick.Slug, values)
	defer destroy(secrets)
	if err != nil {
		return nil, err
	}
	plan(e, pick.Slug, in, req, specs)
	yes := true
	if err := ask.form(ctx, "Add "+pick.Slug, ui.Field{Label: "Apply the plan", Confirm: &yes}); err != nil {
		return nil, err
	}
	if !yes {
		fmt.Fprintln(e.Out, "nothing was changed")
		return nil, nil
	}
	if err := commit(ctx, e, s, pick.Slug, req, specs, secrets); err != nil {
		return nil, err
	}
	return &RepoAdded{Slug: pick.Slug, Values: len(specs), Applied: true}, nil
}

// about: what the wizard read of the repository, said before its questions.
func about(e *cli.Env, slug string, in *Inspected) {
	if in.Empty {
		fmt.Fprintf(e.Out, "%s is empty (no commits yet), so there are no commands to propose from its files\n", slug)
	}
	if len(in.Proposal.Stacks) > 0 {
		fmt.Fprintf(e.Out, "commands proposed from its files (%s)\n", strings.Join(in.Proposal.Stacks, ", "))
	}
	if len(in.Proposal.Needs) > 0 {
		fmt.Fprintf(e.Out, "these commands need %s on the box\n", strings.Join(in.Proposal.Needs, ", "))
	}
	if in.Preparer != "" {
		fmt.Fprintf(e.Out, "it pins its runtimes, and the %s extension installs them. Run %s to add it\n", in.Preparer, boxCommand(e, "ext add "+in.Preparer))
	}
}

// plan: what the wizard will change, shown before it asks to apply.
func plan(e *cli.Env, slug string, in *Inspected, r *addRequest, specs []repoflow.Spec) {
	w := e.Out
	fmt.Fprintf(w, "%s  base %s  %s\n", slug, r.base, in.Visibility)
	fmt.Fprintf(w, "  setup   %s\n", orNone(r.setup))
	fmt.Fprintf(w, "  test    %s\n", orNone(r.test))
	for _, sp := range specs {
		if sp.Class == box.ClassSecret {
			fmt.Fprintf(w, "  secret  %s for %s\n", sp.Name, strings.Join(sp.Hosts, ", "))
		} else {
			fmt.Fprintf(w, "  plain   %s (the agents can read it)\n", sp.Name)
		}
	}
	if len(specs) > 0 {
		warn(e, "during a run, the agents can use a secret on its hosts. Use test or sandbox keys")
		if in.Visibility == "public" {
			warn(e, "anyone can write in a public repository's issues, so an injected prompt can use its secrets")
		}
	}
	if len(r.test) == 0 {
		warn(e, "there is no test command, so only the review checks the agents' changes")
	}
	fmt.Fprintln(w, "the plan:")
	fmt.Fprintln(w, "  write the entry to the admin's ~/.abox/config.json")
	if n := len(specs); n > 0 {
		fmt.Fprintf(w, "  set its %s\n", render.Count(n, "value"))
	}
	fmt.Fprintf(w, "  apply it: agentd reloads and clones %s\n", slug)
}

// commit writes slug's entry, puts its values and applies, one step each.
func commit(ctx context.Context, e *cli.Env, s side, slug string, r *addRequest, specs []repoflow.Spec, values []secret.Secret) error {
	var note string
	var err error
	e.Step("Adding "+slug+" to the configuration", func() (bool, string) {
		if note, err = s.add(ctx, slug, r); err != nil {
			return false, slug + " was not added"
		}
		return true, "Added " + slug + " to the configuration"
	})
	if err != nil {
		return err
	}
	if note != "" {
		warn(e, note)
	}
	if len(specs) > 0 {
		e.Step("Setting "+render.Count(len(specs), "value"), func() (bool, string) {
			if err = s.put(ctx, slug, specs, values); err != nil {
				return false, "Its values were not set"
			}
			return true, "Set " + render.Count(len(specs), "value")
		})
		if err != nil {
			return err
		}
	}
	e.Step("Applying the configuration", func() (bool, string) {
		if err = s.apply(ctx); err != nil {
			return false, apply.NotAppliedWords(err, nil)
		}
		return true, "Applied the configuration"
	})
	return err
}

// askValues: the repository's values from the source chosen: an env file read here (names shown, never values), or
// typed one by one (masked).
func askValues(ctx context.Context, e *cli.Env, ask asks, slug, source string) ([]repoflow.Spec, []secret.Secret, error) {
	switch source {
	case valuesFile:
		path := ""
		err := ask.form(ctx, "Values of "+slug, ui.Field{Label: "Env file (on this machine)", TextInput: &path, Placeholder: ".env",
			Check: func(s string) error {
				if info, err := e.FS.Stat(strings.TrimSpace(s)); err != nil || !info.Mode().IsRegular() {
					return errors.New("no such file")
				}
				return nil
			}})
		if err != nil {
			return nil, nil, err
		}
		path = strings.TrimSpace(path)
		entries, err := sys.ReadDotenv(e.FS, path)
		if err != nil {
			return nil, nil, err
		}
		specs, values, err := fileValues(ctx, e, ask, path, entries)
		kept := map[string]bool{}
		for _, sp := range specs {
			kept[sp.Name] = err == nil
		}
		for _, x := range entries {
			if !kept[x.Name] {
				x.Value.Destroy()
			}
		}
		if err != nil {
			return nil, nil, err
		}
		return specs, values, nil
	case valuesKeys:
		return typedValues(ctx, e, ask, slug)
	}
	return nil, nil, nil
}

// fileValues asks what each variable of an env file is, in one form: a secret (sent to its hosts), a plain value the
// agents may read, or skipped; abox's suggestion first. A variable that can only be skipped (a broken line, a reserved
// or repeated name) is said, not asked. Answers that do not hold are said and the form asked again.
func fileValues(ctx context.Context, e *cli.Env, ask asks, path string, entries []sys.DotenvEntry) ([]repoflow.Spec, []secret.Secret, error) {
	type row struct {
		x            sys.DotenvEntry
		class, hosts string
	}
	var rows []*row
	var fields []ui.Field
	twice := repoflow.Repeated(entries)
	said := map[string]bool{}
	for _, x := range entries {
		s := repoflow.Suggest(x)
		if why, ok := twice[x.Name]; ok && x.Problem == "" {
			if said[x.Name] {
				continue
			}
			said[x.Name] = true
			s.Class, s.Hosts, s.Why, s.Hard = repoflow.ClassSkip, nil, why, true
		}
		if s.Unknown() {
			s.Why = repoflow.WhyUnknown
		}
		fmt.Fprintf(e.Out, "  %s\n", repoflow.Describe(s))
		if s.Hard {
			continue
		}
		r := &row{x: x, class: s.Class, hosts: strings.Join(s.Hosts, ", ")}
		rows = append(rows, r)
		fields = append(fields, ui.Field{Label: x.Name, Radio: &r.class, Options: []string{box.ClassSecret, box.ClassPlain, repoflow.ClassSkip}})
		if len(s.Hosts) == 0 {
			fields = append(fields, ui.Field{Label: x.Name + " hosts", TextInput: &r.hosts, Placeholder: "a secret's: api.example.com", Check: checkHosts})
		}
	}
	if len(rows) == 0 {
		warn(e, path+" has no value to set")
		return nil, nil, nil
	}
	for {
		if err := ask.form(ctx, "Values from "+path, fields...); err != nil {
			return nil, nil, err
		}
		var specs []repoflow.Spec
		var values []secret.Secret
		var bad []string
		for _, r := range rows {
			if r.class == repoflow.ClassSkip {
				continue
			}
			sp := repoflow.Spec{Name: r.x.Name, Class: r.class}
			if r.class == box.ClassSecret {
				sp.Hosts = hostsOf(r.hosts)
			}
			if problems := repoflow.CheckSpec(sp, r.x.Value, nil); len(problems) > 0 {
				bad = append(bad, problems...)
				continue
			}
			specs, values = append(specs, sp), append(values, r.x.Value)
		}
		if len(bad) == 0 {
			return specs, values, nil
		}
		fmt.Fprintln(e.Err, "abox: "+strings.Join(bad, "\nabox: "))
	}
}

// typedValues asks values one at a time, each in a form: its name, its value (masked), a secret or a plain value, a
// secret's hosts (abox's own for a name it knows). An empty name ends them.
func typedValues(ctx context.Context, e *cli.Env, ask asks, slug string) ([]repoflow.Spec, []secret.Secret, error) {
	var specs []repoflow.Spec
	var values []secret.Secret
	for {
		name, value, class, hosts, more := "", "", box.ClassSecret, "", false
		fields := []ui.Field{
			{Label: "Name", TextInput: &name, Placeholder: "none: no more values", Check: func(s string) error {
				if p := box.RepoValueNameProblem(strings.TrimSpace(s)); s != "" && p != "" {
					return errors.New(p)
				}
				return nil
			}},
			{Label: "Value", TextInput: &value, Secret: true},
			{Label: "Kind", Radio: &class, Options: []string{box.ClassSecret, box.ClassPlain}},
			{Label: "Hosts", TextInput: &hosts, Placeholder: "a secret's: api.example.com", Check: checkHosts},
			{Label: "Another value after this one", Confirm: &more},
		}
		for {
			if err := ask.form(ctx, fmt.Sprintf("Value %d of %s", len(specs)+1, slug), fields...); err != nil {
				return specs, values, err
			}
			if name = strings.TrimSpace(name); name == "" {
				return specs, values, nil
			}
			sp := repoflow.Spec{Name: name, Class: class}
			if class == box.ClassSecret {
				if sp.Hosts = hostsOf(hosts); len(sp.Hosts) == 0 {
					if svc, ok := box.SecretServiceFor(name); ok {
						sp.Hosts = svc.Hosts
					}
				}
			}
			v := secret.FromString(value)
			bad := repoflow.CheckSpec(sp, v, nil)
			for _, s := range specs {
				if s.Name == name {
					bad = append(bad, name+": given already")
				}
			}
			if len(bad) == 0 {
				specs, values = append(specs, sp), append(values, v)
				break
			}
			v.Destroy()
			fmt.Fprintln(e.Err, "abox: "+strings.Join(bad, "\nabox: "))
		}
		if !more {
			return specs, values, nil
		}
	}
}

// hostsOf: a hosts field's answer, the hosts it lists.
func hostsOf(answer string) []string {
	var hosts []string
	for _, h := range strings.Split(answer, ",") {
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

func checkHosts(s string) error {
	for _, h := range hostsOf(s) {
		if p := box.NewHostProblem(h); p != "" {
			return errors.New(p)
		}
	}
	return nil
}

func checkBranch(s string) error {
	if s = strings.TrimSpace(s); s == "" || strings.ContainsAny(s, " \t") {
		return errors.New("one branch name")
	}
	return nil
}

// commandsOf: a commands field's answer: the list it was given when left as it was, none when emptied, else the one
// shell line typed (`a && b` runs both).
func commandsOf(answer string, was []string) []string {
	switch answer = strings.TrimSpace(answer); answer {
	case strings.Join(was, " && "):
		return append([]string{}, was...)
	case "":
		return []string{}
	}
	return []string{answer}
}

func orNone(cmds []string) string {
	if len(cmds) == 0 {
		return "(none)"
	}
	return strings.Join(cmds, " && ")
}

func destroy(values []secret.Secret) {
	for _, v := range values {
		v.Destroy()
	}
}

// warn: a warning line among the steps (abox: warning: outside a quiet command).
func warn(e *cli.Env, words string) {
	if e.Progress != nil {
		e.Progress.Warn(words)
		return
	}
	fmt.Fprintf(e.Err, "abox: warning: %s\n", words)
}

// boxCommand: words as the user runs them where this command runs: `sudo abox WORDS` on the box, the client's form
// from a client.
func boxCommand(e *cli.Env, words string) string {
	if e.BoxName != "" {
		return e.BoxHint(e.BoxName) + words
	}
	return "sudo abox " + words
}
