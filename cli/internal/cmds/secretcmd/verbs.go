package secretcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/repoflow"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/proxy"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(setCommand(client), importCommand(client), listCommand(), removeCommand(), putCommand(), proxyCommand())
}

var putVerb = repoflow.PutVerb

type sender = repoflow.Send

// senderFor: on the box, the values set here (seal); from a client, sent to the box's `abox secret put`.
func senderFor(e *cli.Env, client *remote.Client, verb string) (sender, error) {
	if e.BoxName == "" {
		if err := e.Require(cli.NeedRoot|cli.NeedInstalled, verb); err != nil {
			return nil, err
		}
		return func(ctx context.Context, slug string, specs []spec, values []secret.Secret) error {
			return seal(ctx, e, slug, specs, values, false)
		}, nil
	}
	send, err := repoflow.Remote(&e.Env, e, client, false)
	return send, err
}

type setRequest struct {
	hosts []string
	plain bool
}

func setCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"secret", "set"},
		Args:    "[OWNER/REPO] [NAME]",
		Summary: "set a repository's secret or plain value",
		Long: "The value is sealed on the box. The repository's applications see a placeholder, and the box's proxy puts the value only into requests to the " +
			"secret's hosts. The agents can use a secret on those hosts during a run, so use test or sandbox keys.",
		Examples: []string{
			"abox secret set acme/api BILLING_TOKEN --host api.billing.example.com",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
		NoJSON:  true,
	}, func(fs *flag.FlagSet, r *setRequest) {
		fs.Func("host", "a `HOST` the value is sent to (repeatable; *.example.com matches subdomains)", func(v string) error {
			r.hosts = append(r.hosts, v)
			return nil
		})
		fs.BoolVar(&r.plain, "plain", false, "a plain value, which agents can read")
	}, func(ctx context.Context, e *cli.Env, r *setRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("secret set needs a repository, OWNER/REPO, and a NAME")
		if len(args) > 2 || len(args) < 2 && !cli.CanAsk(e) {
			return nil, usage
		}
		if len(args) > 0 && !box.ValidRepoSlug(args[0]) {
			return nil, flow.Usagef("%q is not a valid repository name. Write it as OWNER/REPO", args[0])
		}
		if len(args) == 2 { // what cannot work is refused before anything is asked or sent
			if _, err := setSpec(args[0], args[1], r); err != nil {
				return nil, err
			}
		}
		send, err := senderFor(e, client, "secret set")
		if err != nil {
			return nil, err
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
		name := ""
		if len(args) == 2 {
			name = args[1]
		}
		value, err := readValue(ctx, e, slug, &name, r)
		if err != nil {
			return nil, err
		}
		defer value.Destroy()
		sp, err := setSpec(slug, name, r)
		if err != nil {
			return nil, err
		}
		if bad := checkSpec(sp, value, nil); len(bad) > 0 {
			return nil, errors.New(strings.Join(bad, "\nabox: "))
		}
		return nil, send(ctx, slug, []spec{sp}, []secret.Secret{value})
	})
}

func setSpec(slug, name string, r *setRequest) (spec, error) {
	if !box.ValidRepoSlug(slug) {
		return spec{}, flow.Usagef("%q is not a valid repository name. Write it as OWNER/REPO", slug)
	}
	if p := box.RepoValueNameProblem(name); p != "" {
		return spec{}, flow.Usagef("%s", p)
	}
	if r.plain {
		if len(r.hosts) > 0 {
			return spec{}, flow.Usagef("--plain and --host do not go together, because a plain value has no host")
		}
		return spec{Name: name, Class: box.ClassPlain}, nil
	}
	hosts := r.hosts
	if len(hosts) == 0 {
		svc, ok := box.SecretServiceFor(name)
		if !ok {
			return spec{}, flow.Usagef("%s is not in the catalog. Name the host that its value is sent to with --host HOST, or use --plain for a value that is not secret", name)
		}
		hosts = svc.Hosts
	}
	for _, h := range hosts {
		if p := box.NewHostProblem(h); p != "" {
			return spec{}, flow.Usagef("%s", p)
		}
	}
	return spec{Name: name, Class: box.ClassSecret, Hosts: hosts}, nil
}

type Value struct {
	Repo      string   `json:"repo"`
	Name      string   `json:"name"`
	Class     string   `json:"class"`
	Hosts     []string `json:"hosts,omitempty"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

// List: the values (one repository's when asked), and the box's repositories (its configuration's, every one).
type List struct {
	Values []Value  `json:"values"`
	Repos  []string `json:"repos"`
}

func (l *List) Human(w io.Writer, _ *render.Renderer) {
	if len(l.Values) == 0 {
		fmt.Fprintln(w, "no repository value is set. Run abox secret set OWNER/REPO NAME to set one")
		return
	}
	width := 0
	for _, v := range l.Values {
		width = max(width, len(v.Name))
	}
	repo := ""
	for _, v := range l.Values {
		if v.Repo != repo {
			repo = v.Repo
			fmt.Fprintln(w, repo)
		}
		hosts := "(the agents can read it)"
		if v.Class == box.ClassSecret {
			hosts = "sent to " + strings.Join(v.Hosts, ", ")
		}
		fmt.Fprintf(w, "  %-*s  %-6s  %s  (updated %s)\n", width, v.Name, v.Class, hosts, day(v.UpdatedAt))
	}
}

func day(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func listCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"secret", "list"},
		Args:    "[OWNER/REPO]",
		Summary: "list the repositories' values: names and hosts, never values",
		Examples: []string{
			"abox secret list acme/api --json",
		},
		Where:  cli.OnBox,
		Remote: cli.RemoteDecode,
		Decode: cli.DecodeAs[*List],
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("secret list takes at most one repository, OWNER/REPO")
		}
		repo := ""
		if len(args) == 1 {
			repo = args[0]
		}
		return readList(ctx, e, repo)
	})
}

type removeRequest struct{ all bool }

func removeCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"secret", "remove"},
		Args:    "[OWNER/REPO] [NAME]",
		Summary: "remove a repository's secret or plain value",
		Long:    "The secrets proxy restarts when a secret is removed.",
		Examples: []string{
			"abox secret remove acme/api STRIPE_SECRET_KEY",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot | cli.NeedInstalled,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *removeRequest) {
		fs.BoolVar(&r.all, "all", false, "remove every value of the repository")
	}, func(ctx context.Context, e *cli.Env, r *removeRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("secret remove needs a repository, OWNER/REPO, and a NAME or --all")
		switch {
		case len(args) > 2, r.all && len(args) > 1:
			return nil, usage
		case len(args) == 2, r.all && len(args) == 1:
		case !cli.CanAsk(e):
			return nil, usage
		}
		var read *List
		values := func() (*List, error) { // read once, and only to ask
			if read != nil {
				return read, nil
			}
			var err error
			read, err = readList(ctx, e, "")
			return read, err
		}
		slug, err := cli.Need(ctx, e, args, 0, "repository", usage, func() ([]ui.Item, error) {
			l, err := values()
			if err != nil {
				return nil, err
			}
			return repoItems(l, true), nil
		})
		if err != nil {
			return nil, err
		}
		var names []string
		if !r.all {
			name, err := cli.Need(ctx, e, args, 1, "value", usage, func() ([]ui.Item, error) {
				l, err := values()
				if err != nil {
					return nil, err
				}
				return valueItems(l, slug), nil
			})
			if err != nil {
				return nil, err
			}
			names = []string{name}
		}
		return nil, drop(ctx, e, slug, names)
	})
}

type putRequest struct{ adding bool }

// putCommand is the hidden `abox secret put`: one `NAME=value` line each on stdin, never in an argument. --adding
// (repoflow.AddingFlag, repos add's): the repository is being added, so no warning that it is not one of the box's yet.
func putCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:     putVerb,
		Args:     "OWNER/REPO NAME=secret:HOST[,HOST...]|NAME=plain...",
		MinArgs:  2,
		Summary:  "seal and record a repository's values read from standard input (abox secret set and import send them)",
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemotePassthrough,
		Hidden:   true,
		NoJSON:   true,
		Progress: true,
	}, func(fs *flag.FlagSet, r *putRequest) {
		fs.BoolVar(&r.adding, strings.TrimPrefix(repoflow.AddingFlag, "--"), false, "the repository is being added (abox repos add sends it)")
	}, func(ctx context.Context, e *cli.Env, r *putRequest, args []string) (cli.Result, error) {
		if len(args) < 2 {
			return nil, flow.Usagef("secret put takes OWNER/REPO and a SPEC per value, and reads the values from standard input")
		}
		specs := make([]spec, 0, len(args)-1)
		for _, a := range args[1:] {
			sp, err := parseSpec(a)
			if err != nil {
				return nil, err
			}
			specs = append(specs, sp)
		}
		src, err := sys.LoadSecretSource(e.FS, e.In, "-")
		if err != nil {
			return nil, err
		}
		values := make([]secret.Secret, len(specs))
		for i, sp := range specs {
			v, ok := src.Lookup(sp.Name)
			if !ok {
				return nil, fmt.Errorf("no value for %s on standard input", sp.Name)
			}
			values[i] = v
		}
		return nil, seal(ctx, e, args[0], specs, values, r.adding)
	})
}

// proxyCommand is the hidden `abox secret proxy`: values from the unit's credentials directory.
func proxyCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"secret", "proxy"},
		Summary: "(run by abox-secrets-proxy.service) serve the secrets proxy on 127.0.0.1",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("secret proxy takes no arguments")
		}
		var uids []uint32
		for _, word := range strings.Fields(e.Getenv(box.SecretsProxyUIDsEnv)) {
			uid, err := strconv.ParseUint(word, 10, 32)
			if err != nil {
				return nil, fmt.Errorf("$%s: %q is not a uid", box.SecretsProxyUIDsEnv, word)
			}
			uids = append(uids, uint32(uid))
		}
		if len(uids) == 0 {
			return nil, fmt.Errorf("no account's uid in $%s. The secrets proxy runs only in its unit, %s", box.SecretsProxyUIDsEnv, box.SecretsProxyUnit)
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		cfg, err := proxy.Load(e.FS, p, e.Getenv("CREDENTIALS_DIRECTORY"), e.Getenv("RUNTIME_DIRECTORY"), uids, e.Err)
		if err != nil {
			return nil, err
		}
		return nil, proxy.Run(ctx, cfg)
	})
}
