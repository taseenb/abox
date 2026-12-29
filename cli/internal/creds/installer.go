package creds

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Installer runs the installer's credential operations in its process: on the call's session, a prompter over its
// environment, no terminal, stdin only what the installer hands over. Info lines go to stdout as `   `, warnings as
// `abox: warning:`, failures as `abox: MSG` on stderr (then apply.ErrSaid); an interrupt is sys.ErrInterrupted. No
// operation prints a secret. Operations share the catalog's answers through CatalogKey.
type Installer struct{ Env *flow.Env }

func (in Installer) run(c apply.CredCall, stdin io.Reader, out io.Writer, f func(w *World) error) error {
	e := *in.Env
	e.Session = c.S
	if out != nil {
		e.Out = out
	}
	e.In = strings.NewReader("")
	if stdin != nil {
		e.In = stdin
	}
	e.Prompt = sys.PrompterFromEnv(c.S.Getenv, c.S.Err, c.S.FS)
	e.InTTY, e.OutTTY, e.ErrTTY = false, false, false
	e.Executable = func() (string, error) { return c.Exe, nil }
	safeOut, safeErr := render.NewSafeWriter(e.Out), render.NewSafeWriter(e.Err)
	defer func() { _ = safeOut.Flush(); _ = safeErr.Flush() }()
	e.TermOut, e.TermErr = e.Out, e.Err
	e.Out, e.Err = safeOut, safeErr
	p, err := e.BoxPaths(c.Ctx, false)
	if err == nil {
		w := newWorld(c.Ctx, &e, p)
		w.ab.Cat.CacheKey = c.CatalogKey
		w.seedModel, w.seedSmall = &c.SeedModel, &c.SeedSmall
		w.ab.SeedModel, w.ab.SeedSmall = w.seedModel, w.seedSmall
		err = f(w)
	}
	var exit *flow.ExitError
	var usage *flow.UsageError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit):
		if msg := exit.Error(); msg != "" {
			fmt.Fprintf(e.Err, "abox: %s\n", msg)
		}
		if exit.Code == 130 {
			return sys.ErrInterrupted
		}
	case errors.As(err, &usage):
		fmt.Fprintf(e.Err, "abox: %s\n", usage.Msg)
	default:
		fmt.Fprintf(e.Err, "abox: %s\n", err)
	}
	return apply.ErrSaid
}

func (in Installer) Models(c apply.CredCall, model, small string, nonInteractive bool) (string, string, error) {
	err := in.run(c, nil, nil, func(w *World) error {
		w.seedModel, w.seedSmall = &model, &small
		// the picker reads keys from the installer's terminal (no secret: keys are asked after, by the prompter)
		if in.Env.InTTY && in.Env.OutTTY {
			w.term = &terminal{in: in.Env.In, out: in.Env.TermOut}
		}
		return w.chooseModels(nonInteractive)
	})
	return model, small, err
}

func (in Installer) Acquire(c apply.CredCall, o apply.AcquireOptions) error {
	return in.run(c, nil, nil, func(w *World) error { return w.acquire(o) })
}

// Seal seals the installer's --credential NAME=PATH with value, replacing a sealed one.
func (in Installer) Seal(c apply.CredCall, name string, value io.Reader) error {
	return in.run(c, value, nil, func(w *World) error {
		v, err := secret.FromReader(w.e.In, 1<<20)
		if err != nil || v.Len() == 0 {
			return fmt.Errorf("no value for %s", name)
		}
		defer v.Destroy()
		var sealed bool
		if id, ok := strings.CutPrefix(name, "provider_"); ok {
			sealed, err = w.sealTested(id, name, v)
		} else {
			sealed, err = w.sealExtTested(c.Exts, name, v)
		}
		if err != nil || !sealed {
			return err
		}
		w.info("%s sealed (%s)", name, box.CredentialFile(name))
		return nil
	})
}

// acquire records every retained, still sealed credential, then asks for the providers' keys.
func (w *World) acquire(o apply.AcquireOptions) error {
	w.given = o.Given
	if o.Beside != "" {
		return w.acquireBeside(o.Beside, o.NonInteractive)
	}
	if err := w.store.RecordRetained(); err != nil {
		return err
	}
	return w.acquireProviders(o.NonInteractive)
}

func (in Installer) Status(c apply.CredCall) error {
	return in.run(c, nil, nil, func(w *World) error {
		w.status().Human(w.e.Out, nil)
		return nil
	})
}

// acquireProviders asks for every provider key the configuration needs (its models', then its extensions':
// apply.ModelProviders); a missing key is never a failure. A secret file names a key provider_<id>=....
func (w *World) acquireProviders(nonInteractive bool) error {
	cfg := w.config()
	for _, id := range apply.ModelProviders(cfg, append(w.ab.ConfiguredModels(cfg, w.ab.Cat), w.extModels(cfg)...)) {
		if id == "" {
			continue
		}
		if err := w.acquireProvider(cfg, id, nonInteractive); err != nil {
			return err
		}
	}
	return nil
}

// acquireProvider asks for provider id's key; cfg: the configuration as the harness that uses it reads it (its sign-in).
func (w *World) acquireProvider(cfg *box.Config, id string, nonInteractive bool) error {
	if !box.ValidProviderID(id) {
		w.warn("provider id '%s' is not valid, so no key was sealed for it. A provider id uses lower-case letters, digits, '.' and '-'", id)
		return nil
	}
	keys := w.keys()
	cred := keys.CredName(id)
	if keys.Has(cred) {
		w.sealedBefore(cred)
		return w.store.RecordExisting(cred)
	}
	value, ok := w.src.Lookup(cred)
	if (!ok || value.Len() == 0) && !nonInteractive && sys.PromptAvailable(w.e.Getenv, w.e.Prompt) {
		v, err := w.e.Prompt.Password("What is the API key for provider " + id + " (optional, Enter to skip; input hidden)? ")
		if quit := w.askError(err, cred); quit != nil && errors.Is(err, sys.ErrInterrupted) {
			return quit
		}
		if err == nil {
			value, ok = v, true
		}
	}
	if ok && value.Len() > 0 {
		sealed, err := w.sealTested(id, cred, value)
		value.Destroy()
		if err != nil || !sealed {
			return err
		}
		w.info("%s sealed", cred)
	} else if cfg.SignIn(id) {
		w.info("provider %s needs no key, because the harness runs its models on its own sign-in", id)
	} else {
		w.info("provider %s has no key yet. Run sudo abox provider login %s to seal one", id, id)
	}
	return nil
}

// keyRefused is `abox probe llm`'s line for a key that the provider's API refused.
var keyRefused = regexp.MustCompile(`(?m)^llm: the provider refused the key \(HTTP ([0-9]{3})\)$`)

// sealTested seals credential name, provider id's key, unless the provider refuses it (false, said): a key that abox
// cannot test now (no API it can test, no answer, another failure) is sealed.
func (w *World) sealTested(id, name string, value secret.Secret) (bool, error) {
	var probe []string
	if box.ValidProviderCredential(name) {
		probe = w.probeArgs(nil, id, name)
	}
	if probe == nil {
		w.info("abox cannot test provider %s's API, so %s is sealed without a test", id, name)
		return true, w.store.Seal(name, value)
	}
	staged, err := w.store.Stage(name, ".rotate", value)
	if err != nil {
		return false, err
	}
	var lines bytes.Buffer
	ok := w.ab.ProbeTo(io.MultiWriter(sys.DetailsOf(w.e.Out), &lines), name, staged, nil, probe...)
	if w.ctx.Err() != nil {
		return false, w.interrupted(staged)
	}
	if m := keyRefused.FindStringSubmatch(lines.String()); !ok && m != nil {
		w.store.Discard(staged)
		w.warn("provider %s refused the key (HTTP %s), so the installer did not seal it. Seal another key with sudo abox provider login %s", id, m[1], id)
		return false, nil
	}
	if !ok || box.KeyUntested(lines.String()) {
		w.info("abox could not test %s, so it is sealed without a test", name)
	}
	return true, w.store.Commit(name, staged)
}

// interrupted drops the value staged at file: a signal ended its test, so nothing is sealed and the installer stops.
func (w *World) interrupted(file string) error {
	w.store.Discard(file)
	return flow.Exit(130)
}

// sealExtTested seals an extension's credential unless the extension's own test op refuses it (false, said). exts: the
// extensions that the install adds, with their options; they are not installed yet, so the op runs from the release's
// tree on the staged value. A test that cannot run, or that fails for another reason, does not stop the seal: the
// install's credential check runs the op again and says so.
func (w *World) sealExtTested(exts map[string]map[string]any, name string, value secret.Secret) (bool, error) {
	staged, err := w.store.Stage(name, ".rotate", value)
	if err != nil {
		return false, err
	}
	t, err := w.testStaged(exts, name, staged)
	switch {
	case w.ctx.Err() != nil:
		return false, w.interrupted(staged)
	case err != nil:
		w.info("abox could not test %s (%v), so it is sealed without a test", name, err)
	case t.refusal != "":
		w.store.Discard(staged)
		w.warn("extension %s refused %s (%s), so the installer did not seal it. Seal another one with sudo abox %s", t.id, name, value.Scrub(t.refusal), t.seal)
		return false, nil
	case t.failed != "":
		w.info("the test of %s did not pass (%s), which does not say that it is wrong, so it is sealed", name, value.Scrub(t.failed))
	case !t.ran:
		w.info("no extension of this install tests %s under its options, so it is sealed without a test", name)
	}
	return true, w.store.Commit(name, staged)
}

// stagedTest is the test of a staged credential by its extension's test op: whether it ran on the credential, its refusal
// ("" none), why it failed with no refusal ("" it did not), the extension and its command that seals the credential.
type stagedTest struct {
	ran                       bool
	refusal, failed, id, seal string
}

// testStaged runs the test op of the extension of exts that declares credential name on the value staged at file.
func (w *World) testStaged(exts map[string]map[string]any, name, file string) (t stagedTest, err error) {
	if len(exts) == 0 {
		return t, nil
	}
	runner, err := engine.NewOpRunner(w.ctx, w.ab)
	if err != nil {
		return t, err
	}
	for _, m := range runner.Declaring(name) {
		options, added := exts[m.ID]
		if !added {
			continue
		}
		call, err := runner.PrepareTest(m.ID, name, file, options)
		if call == nil || err != nil {
			return t, err
		}
		request := engine.OpRequest{Op: call.Name, Args: map[string]any{}, Options: options, Box: map[string]any{}}
		answer, _, err := call.Run(w.ctx, w.e.Runner, request, sys.DetailsOf(w.e.Out))
		if err != nil {
			return t, err
		}
		t.id, t.seal = m.ID, m.SealCommand(name)
		t.ran, t.refusal, t.failed = readTest(answer)
		return t, nil
	}
	return t, nil
}

// testPart is what a part of a test op's result says, and what the result, or the whole answer, may say too.
type testPart struct {
	Rejected      bool
	Error, Status string
}

// readTest reads a test op's answer (abox:ext's TestResult). refusal: why a credential is bad, the error next to
// `rejected: true`, in a part, at the result's top or at the answer's. failed: the error of a part, or of the top, that failed
// without it (no network, a missing permission), which leaves the credential in doubt. ran is false when every part has a `status`:
// the op tested none of them (the options do not use it, or it is not sealed).
func readTest(answer []byte) (ran bool, refusal, failed string) {
	var top, result testPart
	var doc struct{ Result json.RawMessage }
	if json.Unmarshal(answer, &doc) != nil {
		return true, "", ""
	}
	var named map[string]json.RawMessage
	_, _, _ = json.Unmarshal(answer, &top), json.Unmarshal(doc.Result, &result), json.Unmarshal(doc.Result, &named)
	parts, untested := 0, 0
	for _, name := range slices.Sorted(maps.Keys(named)) {
		var part testPart
		if json.Unmarshal(named[name], &part) != nil {
			continue // ok, error or rejected, not a part
		}
		if part.Rejected {
			return true, cmp.Or(part.Error, name+" rejected"), ""
		}
		if parts++; part.Status != "" {
			untested++
		} else if failed == "" {
			failed = part.Error
		}
	}
	if top.Rejected || result.Rejected {
		return true, cmp.Or(result.Error, top.Error, failed, "rejected"), ""
	}
	if parts > 0 && untested == parts {
		return false, "", ""
	}
	failed = cmp.Or(failed, result.Error, top.Error)
	if parts == 0 && failed == "" && string(named["ok"]) == "false" {
		failed = "it gave no reason"
	}
	return true, "", failed
}
