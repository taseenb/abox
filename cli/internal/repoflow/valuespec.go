package repoflow

// How values are entered and sent to the box, shared by `abox secret set|import` and the `repos add` wizard.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

var PutVerb = []string{"secret", "put"}

type Spec struct {
	Name  string
	Class string
	Hosts []string
}

func (s Spec) Arg() string {
	if s.Class == box.ClassPlain {
		return s.Name + "=" + box.ClassPlain
	}
	return s.Name + "=" + box.ClassSecret + ":" + strings.Join(s.Hosts, ",")
}

func ParseSpec(text string) (Spec, error) {
	name, rest, ok := strings.Cut(text, "=")
	class, hosts, _ := strings.Cut(rest, ":")
	switch {
	case !ok || name == "":
	case class == box.ClassPlain && hosts == "":
		return Spec{Name: name, Class: box.ClassPlain}, nil
	case class == box.ClassSecret && hosts != "":
		return Spec{Name: name, Class: box.ClassSecret, Hosts: strings.Split(hosts, ",")}, nil
	}
	return Spec{}, flow.Usagef("%q is not NAME=secret:HOST[,HOST...] or NAME=plain", text)
}

func CheckSpec(s Spec, value secret.Secret, reserved map[string]string) []string {
	var bad []string
	if p := box.RepoValueNameProblem(s.Name); p != "" {
		bad = append(bad, s.Name+": "+p)
	} else if who, ok := reserved[s.Name]; ok {
		bad = append(bad, fmt.Sprintf("%s: %s is reserved on this box, because %s sets it", s.Name, s.Name, who))
	}
	switch s.Class {
	case box.ClassSecret:
		if len(s.Hosts) == 0 {
			bad = append(bad, s.Name+": a secret needs a host that its value is sent to. Use --host HOST")
		}
		for _, h := range s.Hosts {
			if p := box.NewHostProblem(h); p != "" {
				bad = append(bad, s.Name+": "+p)
			}
		}
		if p := value.LineProblem(box.MaxSecretValue); p != "" {
			bad = append(bad, s.Name+": "+p)
		}
	case box.ClassPlain:
		if p := box.PlainValueProblem(sys.PlainText(value)); p != "" {
			bad = append(bad, s.Name+": "+p)
		}
	}
	return bad
}

// NameWord: a value's name for the audit trail, or "a value" (what was given might be a value).
func NameWord(name string) string {
	if box.RepoValueNameProblem(name) == "" {
		return name
	}
	return "a value"
}

func ClassWord(class string) string {
	if class == box.ClassPlain || class == box.ClassSecret {
		return class
	}
	return "?"
}

// PutAudit: the audit arguments of a put: each value's name and class, never a value or a host.
func PutAudit(slug string, specs []Spec) map[string]any {
	if !box.ValidRepoSlug(slug) {
		return nil
	}
	names := make([]string, 0, len(specs))
	for _, s := range specs {
		names = append(names, NameWord(s.Name)+"="+ClassWord(s.Class))
	}
	return map[string]any{"repo": slug, "values": strings.Join(names, ",")}
}

func RemoveAudit(slug string, names []string) map[string]any {
	if !box.ValidRepoSlug(slug) {
		return nil
	}
	switch len(names) {
	case 0:
		return map[string]any{"repo": slug, "all": true}
	case 1:
		return map[string]any{"repo": slug, "name": NameWord(names[0])}
	}
	words := make([]string, len(names))
	for i, n := range names {
		words[i] = NameWord(n)
	}
	return map[string]any{"repo": slug, "names": strings.Join(words, ",")}
}

func PromptError(err error) error {
	switch {
	case errors.Is(err, sys.ErrInterrupted):
		return flow.Exit(130)
	case errors.Is(err, sys.ErrNoInput):
		return errors.New("no answer was given, so nothing was changed. Ctrl-D ends the questions")
	}
	return err
}

type Send func(ctx context.Context, slug string, specs []Spec, values []secret.Secret) error

// AddingFlag is `abox secret put`'s flag for a repository being added (repos add): the box's Values.Adding.
const AddingFlag = "--adding"

// Remote is a client's Send: one root request to `abox secret put`, the values on stdin, for the command from.
// adding: the repository is being added (AddingFlag).
func Remote(e *flow.Env, from remote.Origin, client *remote.Client, adding bool) (Send, error) {
	if client == nil {
		return nil, errors.New("this build cannot reach boxes")
	}
	b, err := client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, slug string, specs []Spec, values []secret.Secret) error {
		args := []string{slug}
		if adding {
			args = []string{AddingFlag, slug}
		}
		names := make([]string, len(specs))
		for i, sp := range specs {
			args = append(args, sp.Arg())
			names[i] = sp.Name
		}
		lines := sys.ValueLines(names, values)
		defer lines.Destroy()
		_, err := client.Exec(ctx, e.Session, remote.Request{From: from, Box: b, Verb: PutVerb, Args: args, Mode: remote.ModePassthrough,
			Root: true, Stdin: lines.Reader()})
		return err
	}, nil
}
