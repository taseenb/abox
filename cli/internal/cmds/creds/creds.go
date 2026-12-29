// Package creds holds the credential verbs (`auth`, `provider`, `model`): each checks its words, then runs its
// operation (the web's admin helper runs the same, audited). Write verbs answer --json with the result; their lines go
// to stderr.
package creds

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	core "github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry) {
	reg.Add(authStatus(), authTest(), authSet(),
		providerList(), providerTest(), providerLogin(), providerLogout(),
		modelPick(), modelShow(), modelSet(), modelList())
}

// do runs the operation for the CLI as the sudo user; under --json lines go to stderr so the result is alone on stdout.
func do(ctx context.Context, e *cli.Env, name string, args any) (any, error) {
	if e.JSON {
		env := *e
		env.Out = e.Err
		e = &env
	}
	return opverb.Do(ctx, e, name, args)
}

type written struct{ v any }

func (written) Human(io.Writer, *render.Renderer) {}

func (r written) MarshalJSON() ([]byte, error) { return jsonOf(r.v) }

type AuthStatus struct {
	*ops.AuthView
}

func (s AuthStatus) Human(w io.Writer, _ *render.Renderer) {
	for _, c := range s.Credentials {
		switch {
		case c.Unused:
			fmt.Fprintf(w, "  %-45s sealed  %s (no model uses it)\n", c.Label, c.File)
		case c.NotUsed != "" && c.Sealed:
			fmt.Fprintf(w, "  %-45s sealed  %s (not used with %s)\n", c.Label, c.File, c.NotUsed)
		case c.NotUsed != "":
			fmt.Fprintf(w, "  %-45s not used (%s)\n", c.Label, c.NotUsed)
		case c.Sealed:
			fmt.Fprintf(w, "  %-45s sealed  %s\n", c.Label, c.File)
		case c.Provider != "":
			fmt.Fprintf(w, "  %-45s MISSING  (sudo abox provider login %s)\n", c.Label, c.Provider)
		default:
			fmt.Fprintf(w, "  %-45s MISSING\n", c.Label)
		}
		if c.Sealed && c.Probe != nil {
			fmt.Fprintf(w, "%*slast probe: %s\n", nested, "", ProbeLine(*c.Probe, s.Now))
		}
	}
	if s.KeyMode != "" {
		fmt.Fprintf(w, "  %-45s %s\n", "Sealing key", s.KeyMode)
	}
}

// nested: the column of a row's own line under it (a credential's last probe, a test's answer).
const nested = 4

func ProbeLine(r box.ProbeRecord, now time.Time) string {
	line := r.Verdict
	if age := ops.AuthCredentialAge(r, now); age != "" {
		line += ", " + age
	}
	var saw []string
	if r.Login != "" {
		saw = append(saw, "login "+r.Login)
	}
	if r.ExpiresInDays != nil {
		saw = append(saw, fmt.Sprintf("expires in %d day(s)", *r.ExpiresInDays))
	}
	if r.Note != "" {
		saw = append(saw, r.Note)
	}
	if len(saw) > 0 {
		line += " (" + strings.Join(saw, "; ") + ")"
	}
	return line
}

func authStatus() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"auth", "status"},
		Summary: "show which credentials are sealed and their last test",
		Long: "Lists the extensions' credentials and the providers' keys: sealed or missing, and the last test's result. " +
			"It never reads or prints a value.",
		Examples:  []string{"sudo abox auth status"},
		Where:     cli.OnBox,
		Remote:    cli.RemotePassthrough,
		SudoOnBox: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("auth status takes no arguments")
		}
		res, err := do(ctx, e, "auth.status", ops.NoArgs{})
		if err != nil {
			return nil, err
		}
		return AuthStatus{res.(*ops.AuthView)}, nil
	})
}

// AuthTested is auth test's lines: each extension's test op, a line saying how it went (with -v, its whole answer).
type AuthTested struct {
	*ops.ExtTested
	verbose bool
}

func (t AuthTested) Human(w io.Writer, _ *render.Renderer) {
	if len(t.Results) == 0 {
		fmt.Fprintln(w, "no installed extension declares an op named test")
		return
	}
	for _, id := range slices.Sorted(maps.Keys(t.Results)) {
		row := t.Results[id]
		switch {
		case row.NotConnected != "":
			fmt.Fprintf(w, "! %s: not connected yet. Run %s\n", render.Safe(id), render.Line(row.NotConnected))
		case row.OK:
			fmt.Fprintf(w, "✓ %s: its credentials work%s\n", render.Safe(id), render.Line(kinds(row)))
			for _, warning := range partsSaid(row, "warning") {
				fmt.Fprintf(w, "! %s: %s\n", render.Safe(id), render.Line(warning))
			}
		default:
			fmt.Fprintf(w, "✗ %s: %s\n", render.Safe(id), render.Line(failure(row)))
		}
		if len(row.Result) > 0 && t.verbose {
			var pretty bytes.Buffer
			if json.Indent(&pretty, row.Result, strings.Repeat(" ", nested), "  ") == nil {
				fmt.Fprintf(w, "%*s%s\n", nested, "", render.Safe(pretty.String()))
			}
		}
	}
}

// kinds: each part's kind, as " (token: classic)" (none: ""). A test's parts may name the credential's kind and a
// warning (a repo host's token: classic or fine-grained, and a classic token's extra scopes), which auth test says.
func kinds(row ops.ExtTestRow) string {
	var parts map[string]any
	_ = json.Unmarshal(row.Result, &parts)
	var said []string
	for _, k := range slices.Sorted(maps.Keys(parts)) {
		if part, ok := parts[k].(map[string]any); ok {
			if kind, ok := part["kind"].(string); ok && kind != "" {
				said = append(said, k+": "+kind)
			}
		}
	}
	if len(said) == 0 {
		return ""
	}
	return " (" + strings.Join(said, ", ") + ")"
}

// partsSaid: each part's field of that name that is a non-empty string, in the parts' order.
func partsSaid(row ops.ExtTestRow, field string) []string {
	var parts map[string]any
	_ = json.Unmarshal(row.Result, &parts)
	var said []string
	for _, k := range slices.Sorted(maps.Keys(parts)) {
		if part, ok := parts[k].(map[string]any); ok {
			if v, ok := part[field].(string); ok && v != "" {
				said = append(said, v)
			}
		}
	}
	return said
}

// failure: why a test failed in a line: its error, else each part's of its answer ("token: no answer"), else its words.
func failure(row ops.ExtTestRow) string {
	if row.Error != "" {
		return row.Error
	}
	var parts map[string]any
	_ = json.Unmarshal(row.Result, &parts)
	var said []string
	for _, k := range slices.Sorted(maps.Keys(parts)) {
		if part, ok := parts[k].(map[string]any); ok {
			if why, ok := part["error"].(string); ok && why != "" {
				said = append(said, k+": "+why)
			}
		}
	}
	if len(said) == 0 {
		return "its test failed. Run it again with -v to see its answer"
	}
	return strings.Join(said, "; ")
}

func authTest() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:      []string{"auth", "test"},
		Args:      "[ID]",
		Summary:   "run the extensions' own tests of their credentials",
		Long:      "Each extension with a test operation checks its own credentials. It exits 1 when one fails.",
		Examples:  []string{"sudo abox auth test -v"},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		switch {
		case len(args) > 1:
			return nil, flow.Usagef("auth test takes at most one extension's id")
		case len(args) == 1 && !ext.IsID(args[0]):
			return nil, flow.Usagef("auth test takes an extension's id")
		}
		id, err := oneOrEvery(ctx, e, args, "extension", ui.Item{Name: "every extension", Note: "each one that declares a test"},
			tested(ctx, e))
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		var res any
		if err := opverb.Waiting(q, "Testing the extensions' credentials", func() (err error) {
			res, err = opverb.Do(ctx, q, "auth.test", ops.AuthTestArgs{ID: id})
			return err
		}); err != nil {
			return nil, done(err)
		}
		t := AuthTested{ExtTested: res.(*ops.ExtTested), verbose: e.Verbose}
		if !t.OK {
			return nil, done(cli.Failed(e, t, 1))
		}
		return t, done(nil)
	})
}

type authRequest struct {
	secretFile string
}

func authSet() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"auth", "set"},
		Args:    "[NAME]",
		Summary: "seal a credential an installed extension declares",
		Long: "Seals NAME, replacing a sealed value, and restarts the extension. On a terminal, it asks for the value " +
			"without showing it. From a client, the --secret-file file is read on the client. For model keys, use sudo abox " +
			"provider login.",
		Examples: []string{
			"sudo abox auth set hindsight_db_password --secret-file db.env",
		},
		Where:         cli.OnBox,
		Needs:         cli.NeedRoot,
		Remote:        cli.RemoteInteractive,
		TerminalOnly:  "Pass the value in a file instead: --secret-file PATH (one NAME=value per line)",
		ClientSecrets: []cli.SecretFlag{{Name: "secret-file"}},
	}, func(fs *flag.FlagSet, r *authRequest) {
		fs.StringVar(&r.secretFile, "secret-file", "", "read the value from `PATH` (NAME=value lines; - for standard input)")
	}, func(ctx context.Context, e *cli.Env, r *authRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("auth set needs a NAME, the credential of an installed extension. For a model's key, run sudo abox provider login PROVIDER")
		if len(args) > 1 {
			return nil, usage
		}
		name, err := cli.Need(ctx, e, args, 0, "credential", usage, credentials(ctx, e))
		if err != nil {
			return nil, err
		}
		if !ext.IsCredentialName(name) {
			return nil, usage
		}
		q, done := e.Quiet()
		res, err := opverb.Do(ctx, asking(ctx, q, "The value of "+name, name), "auth.set", ops.SetArgs{Name: name, SecretFile: r.secretFile})
		if err != nil {
			return nil, done(err)
		}
		return written{res}, done(nil)
	})
}

type ProviderList struct {
	*ops.ProviderView
}

func (l ProviderList) Human(w io.Writer, r *render.Renderer) {
	old := &core.ProviderList{Providers: []core.Provider{}}
	for _, p := range l.Providers {
		old.Providers = append(old.Providers, p.Provider)
	}
	old.Human(w, r)
}

func providerList() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:      []string{"provider", "list"},
		Summary:   "list the model providers and their keys",
		Long:      "Shows each provider's key (sealed, the harness's own sign-in, or missing) and what uses it.",
		Examples:  []string{"sudo abox provider list"},
		Where:     cli.OnBox,
		Remote:    cli.RemotePassthrough,
		SudoOnBox: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("provider list takes no arguments")
		}
		res, err := do(ctx, e, "provider.list", ops.NoArgs{})
		if err != nil {
			return nil, err
		}
		return ProviderList{res.(*ops.ProviderView)}, nil
	})
}

func providerTest() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"provider", "test"},
		Args:    "[PROVIDER]",
		Summary: "test the providers' sealed keys",
		Long: "Sends one request per configured model, from a unit that alone can read the key. It exits 1 when " +
			"one fails.",
		Examples:  []string{"sudo abox provider test acme"},
		Where:     cli.OnBox,
		Remote:    cli.RemoteInteractive,
		SudoOnBox: true,
		NoJSON:    true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("provider test takes at most one provider")
		}
		only, err := oneOrEvery(ctx, e, args, "provider", ui.Item{Name: "every provider", Note: "each one a model uses"},
			providers(ctx, e, sealedProvider))
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		res, err := opverb.Do(ctx, q, "provider.test", ops.ProviderArgs{ID: only})
		if err != nil {
			return nil, done(err)
		}
		if !res.(*ops.Tested).OK {
			return nil, done(flow.Exit(1))
		}
		return nil, done(nil)
	})
}

type loginRequest struct {
	secretFile string
	noTest     bool
}

// noneToChoose: a pick's list, or usage when it is empty (a box with no provider yet: the word is typed).
func noneToChoose(items func() ([]ui.Item, error), usage error) func() ([]ui.Item, error) {
	return func() ([]ui.Item, error) {
		list, err := items()
		if err == nil && len(list) == 0 {
			return nil, usage
		}
		return list, err
	}
}

func providerLogin() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"provider", "login"},
		Args:    "[PROVIDER]",
		Summary: "seal or replace a provider's API key, tested first",
		Long: "A key that fails the test is not sealed, and the old key stays. On a terminal, it asks for the key " +
			"without showing it. From a client, the --secret-file file is read on the client.",
		Examples: []string{
			"sudo abox provider login acme --secret-file keys.env",
		},
		Where:         cli.OnBox,
		Needs:         cli.NeedRoot | cli.NeedInstalled,
		Remote:        cli.RemoteInteractive,
		TerminalOnly:  "Pass the key in a file instead: --secret-file PATH (one provider_<id>=KEY line)",
		ClientSecrets: []cli.SecretFlag{{Name: "secret-file"}},
	}, func(fs *flag.FlagSet, r *loginRequest) {
		fs.StringVar(&r.secretFile, "secret-file", "", "read the key from `PATH` (a provider_<id>=KEY line; - for standard input)")
		fs.BoolVar(&r.noTest, "no-test", false, "seal the key without testing it")
	}, func(ctx context.Context, e *cli.Env, r *loginRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("provider login needs one provider. Run sudo abox provider list to see them")
		if len(args) > 1 {
			return nil, flow.Usagef("provider login takes one provider")
		}
		id, err := cli.Need(ctx, e, args, 0, "provider", usage, noneToChoose(providers(ctx, e, anyProvider), usage))
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		res, err := opverb.Do(ctx, asking(ctx, q, id+"'s API key", "Key"), "provider.login",
			ops.LoginArgs{ID: id, Test: !r.noTest, SecretFile: r.secretFile})
		if err != nil {
			return nil, done(err)
		}
		return written{res}, done(nil)
	})
}

func providerLogout() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"provider", "logout"},
		Args:    "[PROVIDER]",
		Summary: "remove a provider's unused key",
		Long: "It is refused while a model or an extension uses the key (abox model show lists them). A provider the " +
			"harness signs in to then uses that sign-in.",
		Examples: []string{"sudo abox provider logout acme"},
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemoteInteractive,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		usage := flow.Usagef("provider logout needs one provider. Run sudo abox provider list to see them")
		if len(args) > 1 {
			return nil, flow.Usagef("provider logout takes one provider")
		}
		id, err := cli.Need(ctx, e, args, 0, "provider", usage, providers(ctx, e, sealedProvider))
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		res, err := opverb.Do(ctx, q, "provider.logout", ops.ProviderArgs{ID: id})
		if err != nil {
			return nil, done(err)
		}
		return written{res}, done(nil)
	})
}

func jsonOf(v any) ([]byte, error) { return json.Marshal(v) }
