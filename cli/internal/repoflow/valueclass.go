package repoflow

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

const ClassSkip = "skip"

// WhyUnknown: why a name abox does not know is skipped unless the admin says otherwise.
const WhyUnknown = "abox does not know it"

const whyUnknownCLI = WhyUnknown + ". Answer p for a plain value that the agents can read, or s for a secret"

type Suggestion struct {
	Entry sys.DotenvEntry
	Class string
	Hosts []string
	Why   string
	// Hard: the variable can only be skipped (broken line or reserved name).
	Hard bool
}

func Suggest(e sys.DotenvEntry) Suggestion {
	s := Suggestion{Entry: e}
	switch {
	case e.Problem != "":
		s.Class, s.Why, s.Hard = ClassSkip, e.Problem, true
	case box.RepoValueNameProblem(e.Name) != "":
		s.Class, s.Why, s.Hard = ClassSkip, box.RepoValueNameProblem(e.Name), true
	default:
		if svc, ok := box.SecretServiceFor(e.Name); ok {
			s.Class, s.Hosts, s.Why = box.ClassSecret, svc.Hosts, svc.Name+"'s key"
		} else if svc, ok := box.PlainServiceFor(e.Name); ok {
			s.Class, s.Why = box.ClassPlain, svc.Name+"'s setting, not a secret"
		} else if e.LooksSecret || SecretName(e.Name) {
			s.Class, s.Why = ClassSkip, "looks secret, and abox does not know its host"
		} else if p := box.PlainValueProblem(sys.PlainText(e.Value)); p != "" {
			s.Class, s.Why = ClassSkip, p
		} else {
			// unknown: never plain unless the admin says so (the agents read a plain value)
			s.Class, s.Why = ClassSkip, whyUnknownCLI
		}
	}
	return s
}

// Repeated: the names given more than once, each with why every line is skipped: the store takes a name once per batch.
func Repeated(entries []sys.DotenvEntry) map[string]string {
	lines := map[string][]int{}
	for _, e := range entries {
		if e.Name != "" && e.Problem == "" {
			lines[e.Name] = append(lines[e.Name], e.Line)
		}
	}
	out := map[string]string{}
	for name, at := range lines {
		if len(at) > 1 {
			out[name] = givenTwice(name, at)
		}
	}
	return out
}

// givenTwice names at most three lines: one reason per name, shared by its entries (one per line was quadratic).
func givenTwice(name string, at []int) string {
	times := "twice"
	if len(at) > 2 {
		times = strconv.Itoa(len(at)) + " times"
	}
	var shown []string
	for _, n := range at[:min(len(at), 3)] {
		shown = append(shown, strconv.Itoa(n))
	}
	list := strings.Join(shown[:len(shown)-1], ", ") + " and " + shown[len(shown)-1]
	if len(at) > 3 {
		list = strings.Join(shown, ", ") + fmt.Sprintf(" and %d more", len(at)-3)
	}
	return name + " is given " + times + " (lines " + list + "): one may be imported"
}

func (s Suggestion) Unknown() bool { return s.Why == whyUnknownCLI }

var secretWords = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "PASS", "PRIVATE", "CREDENTIAL", "AUTH", "DSN", "SALT", "SIGNING"}

func SecretName(name string) bool {
	for _, part := range strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool { return r == '_' || r == '.' || r == '-' }) {
		for _, w := range secretWords {
			if part == w || strings.HasSuffix(part, w) && len(part) > len(w)+1 {
				return true
			}
		}
	}
	return false
}

func Describe(s Suggestion) string {
	name := s.Entry.Name
	if name == "" {
		name = fmt.Sprintf("(line %d)", s.Entry.Line)
	}
	what := s.Class
	if s.Class == box.ClassSecret {
		what += " for " + strings.Join(s.Hosts, ", ")
	}
	return fmt.Sprintf("%-24s %s: %s", name, what, s.Why)
}

func Ask(p sys.Prompter, errw io.Writer, s Suggestion) (Suggestion, error) {
	for {
		answer, err := p.Ask(fmt.Sprintf("How should %s be stored ([Enter] %s, s(ecret), p(lain) or k to skip)? ", s.Entry.Name, s.Class))
		if err != nil {
			return s, PromptError(err)
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "":
			return s, nil
		case "k", "skip":
			s.Class = ClassSkip
			return s, nil
		case "p", "plain":
			if prob := box.PlainValueProblem(sys.PlainText(s.Entry.Value)); prob != "" {
				fmt.Fprintf(errw, "abox: %s cannot be a plain value: %s\n", s.Entry.Name, prob)
				continue
			}
			s.Class, s.Hosts = box.ClassPlain, nil
			return s, nil
		case "s", "secret":
			if len(s.Hosts) == 0 || s.Class != box.ClassSecret {
				hosts, err := AskHosts(p, errw, s.Entry.Name)
				if err != nil {
					return s, err
				}
				if hosts == nil {
					continue
				}
				s.Hosts = hosts
			}
			s.Class = box.ClassSecret
			return s, nil
		}
	}
}

func AskHosts(p sys.Prompter, errw io.Writer, name string) ([]string, error) {
	answer, err := p.Ask(fmt.Sprintf("Which hosts is the value of %s sent to (comma-separated, such as api.example.com)? ", name))
	if err != nil {
		return nil, PromptError(err)
	}
	var hosts []string
	for _, h := range strings.Split(answer, ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if prob := box.NewHostProblem(h); prob != "" {
			fmt.Fprintf(errw, "abox: %s\n", prob)
			return nil, nil
		}
		hosts = append(hosts, h)
	}
	return hosts, nil
}

func Filter(entries []sys.DotenvEntry, only, except string) ([]sys.DotenvEntry, error) {
	set := func(list string) map[string]bool {
		m := map[string]bool{}
		for _, n := range strings.Split(list, ",") {
			if n = strings.TrimSpace(n); n != "" {
				m[n] = true
			}
		}
		return m
	}
	keep, drop := set(only), set(except)
	var out []sys.DotenvEntry
	found := map[string]bool{}
	for _, x := range entries {
		if (len(keep) > 0 && !keep[x.Name]) || drop[x.Name] {
			continue
		}
		found[x.Name] = true
		out = append(out, x)
	}
	for n := range keep {
		if !found[n] {
			return nil, fmt.Errorf("--only names %s, which the file does not have", n)
		}
	}
	return out, nil
}

// Choose prints and (unless yes) asks about each variable; dryRun only prints; repeated names once.
func Choose(p sys.Prompter, out, errw io.Writer, entries []sys.DotenvEntry, yes, dryRun bool) ([]Spec, []secret.Secret, error) {
	var specs []Spec
	var values []secret.Secret
	twice := Repeated(entries)
	said := map[string]bool{}
	for _, x := range entries {
		s := Suggest(x)
		if why, ok := twice[x.Name]; ok && x.Problem == "" {
			if said[x.Name] {
				continue
			}
			said[x.Name] = true
			s.Class, s.Hosts, s.Why, s.Hard = ClassSkip, nil, why, true
		}
		fmt.Fprintf(out, "  %s\n", Describe(s))
		if dryRun {
			continue
		}
		if !yes && !s.Hard {
			var err error
			if s, err = Ask(p, errw, s); err != nil {
				return nil, nil, err
			}
		}
		if s.Class == ClassSkip {
			continue
		}
		specs = append(specs, Spec{Name: s.Entry.Name, Class: s.Class, Hosts: s.Hosts})
		values = append(values, s.Entry.Value)
	}
	return specs, values, nil
}
