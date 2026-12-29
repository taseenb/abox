//go:build aboxtesthooks

package creds

import (
	"context"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// SuiteOp runs one of the credential operations the shell suites call (`internal secrets|models -- OP ...`), test build
// only: the installer's operations and the probes. They print what a caller reads on stdout (exit 0 true, 1 false,
// other an error), info as `   `, warnings as `abox: warning:`. No operation prints a secret. A suite's operations
// share the catalog's answers through ABOX_CATALOG_CACHE_KEY. Callers pass `--` before the operation so its options are
// words.
func SuiteOp(ctx context.Context, e *flow.Env, group, op string, args []string) error {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return err
	}
	w := newWorld(ctx, e, p)
	w.ab.Cat.CacheKey = testhooks.Getenv(e.Getenv, "ABOX_CATALOG_CACHE_KEY")
	switch group {
	case "secrets":
		return w.secretsOp(op, args)
	case "models":
		return w.modelsOp(op, args)
	}
	return usage(group, op)
}

func usage(group, op string) error {
	return flow.Usagef("internal %s: unknown operation or arguments: %s", group, op)
}

func (w *World) secretsOp(op string, args []string) error {
	switch {
	case op == "status" && len(args) == 0:
		w.status().Human(w.e.Out, nil)
		return nil
	case op == "acquire":
		return w.internalAcquire(args)
	case op == "probe":
		return w.internalProbe(args)
	}
	return usage("secrets", op)
}

func (w *World) sourceFlags(args []string) ([]string, string, error) {
	var rest []string
	path, hash := "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--secret-file", "--secret-hash":
			if i+1 >= len(args) {
				return nil, "", flow.Usagef("%s needs a value", args[i])
			}
			if args[i] == "--secret-file" {
				path = args[i+1]
			} else {
				hash = args[i+1]
			}
			i++
		default:
			rest = append(rest, args[i])
		}
	}
	if path != "" {
		if err := w.load(path); err != nil {
			return nil, "", err
		}
	}
	return rest, hash, nil
}

func (w *World) internalAcquire(args []string) error {
	rest, _, err := w.sourceFlags(args)
	if err != nil {
		return err
	}
	defer w.forget()
	o := apply.AcquireOptions{}
	for _, a := range rest {
		switch a {
		case "--non-interactive":
			o.NonInteractive = true
		default:
			return usage("secrets", "acquire "+a)
		}
	}
	return w.acquire(o)
}

// internalProbe's lines go to stdout for the callers; its exit status is the answer.
func (w *World) internalProbe(args []string) error {
	if len(args) < 2 {
		return usage("secrets", "probe")
	}
	name := args[0]
	var setenv []string
	rest := args[1:]
	for len(rest) >= 2 && rest[0] == "--setenv" {
		setenv = append(setenv, rest[1])
		rest = rest[2:]
	}
	if len(rest) == 0 || rest[0] != "--" {
		return usage("secrets", "probe "+name)
	}
	if !w.probe(name, w.store.File(name), setenv, rest[1:]...) {
		return flow.Exit(1)
	}
	return nil
}

func (w *World) modelsOp(op string, args []string) error {
	if op == "wizard" {
		return w.suiteWizard(args)
	}
	return usage("models", op)
}

// suiteWizard is Installer.Models with the seeds written to --out FILE as NAME=value (references, not secrets).
func (w *World) suiteWizard(args []string) error {
	nonInteractive := false
	model, small, out := "", "", ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--non-interactive":
			nonInteractive = true
		case "--model", "--small-model", "--out":
			if i+1 >= len(args) {
				return usage("models", "wizard "+a)
			}
			switch a {
			case "--model":
				model = args[i+1]
			case "--small-model":
				small = args[i+1]
			default:
				out = args[i+1]
			}
			i++
		default:
			return usage("models", "wizard "+a)
		}
	}
	if out == "" {
		return usage("models", "wizard (no --out)")
	}
	w.seedModel, w.seedSmall = &model, &small
	if w.ab != nil {
		// the installer's choice, as install.sh with no --harness: the models are checked against its catalog
		w.ab.UseHarness(box.DefaultHarness())
	}
	if err := w.chooseModels(nonInteractive); err != nil {
		return err
	}
	text := "ABOX_SEED_MODEL=" + *w.seedModel + "\nABOX_SEED_SMALL_MODEL=" + *w.seedSmall + "\n"
	return w.e.FS.WriteFile(out, []byte(text), 0o600)
}
