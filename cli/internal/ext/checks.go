package ext

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Probe is a command check `abox doctor` runs for every installed extension, sandboxed as its hooks. The doctor also
// checks every unit abox wrote or its packages bring, and /health of each provided contract, undeclared.
type Probe struct {
	Command []string `json:"command,omitempty"`
	// Name: the entry's checks.NAME export, when there is no command.
	Name    string  `json:"name,omitempty"`
	Timeout Seconds `json:"timeout,omitempty"`
	// Reads: files of the agents' home (~/REL) the check reads, which its sandbox hides: root copies each into it at its
	// own path, read-only (engine.CommandCheck).
	Reads []string `json:"reads,omitempty"`
}

// ProbeReadsMax files a check reads, each ProbeReadMax bytes at most.
const (
	ProbeReadsMax = 4
	ProbeReadMax  = 1 << 20
)

// CheckWarnExit: an export check that warns ({warn: TEXT}) exits so through abox's runner: the doctor shows a warning,
// not a failure. A command check's exit 3 stays a failure (its own program's).
const CheckWarnExit = 3

// checkReads: m's check files of the agents' home, each once.
func (m *Manifest) checkReads() []string {
	var out []string
	for _, c := range m.Checks {
		for _, r := range c.Reads {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

var checkNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// checkReadsPattern: a plain path in the agents' home (plainPath), bound into a check's sandbox.
var checkReadsPattern = regexp.MustCompile(`^~/[A-Za-z0-9._-][A-Za-z0-9._/-]*$`)

const (
	ProbeTimeoutMax     = 30
	ProbeCommandTimeout = 10
)

// CommandTimeout: the check's bound in seconds.
func (c Probe) CommandTimeout() int {
	if c.Timeout > 0 {
		return min(int(c.Timeout), ProbeTimeoutMax)
	}
	return ProbeCommandTimeout
}

func (m *Manifest) checkProbes(p *problems, has Payload) {
	names := map[string]bool{}
	for i, c := range m.Checks {
		at := fmt.Sprintf("checks[%d]", i)
		switch {
		case c.Command != nil && c.Name != "":
			p.add("%s: give command or name, not both", at)
		case c.Command != nil:
			m.checkCommand(p, at+".command", c.Command, has, nil, false)
		case c.Name == "":
			p.add("%s: give command, or name (the entry's export checks.NAME)", at)
		case !checkNamePattern.MatchString(c.Name):
			p.add("%s.name %q is not a check's name (lowercase letters, digits and _, a letter first, 32 at most)", at, c.Name)
		case names[c.Name]:
			p.add("%s.name: %s is given twice", at, c.Name)
		case m.Entry == "":
			p.add("%s", noEntry(at, "command"))
		}
		names[c.Name] = true
		if c.Timeout < 0 || c.Timeout > ProbeTimeoutMax {
			p.add("%s.timeout must be 0-%d seconds", at, ProbeTimeoutMax)
		}
		if len(c.Reads) > ProbeReadsMax {
			p.add("%s.reads: %d files at most", at, ProbeReadsMax)
		}
		for j, r := range c.Reads {
			// the sandbox's properties are space-separated lists, and a ':' starts a bind's options
			if rel, ok := strings.CutPrefix(r, "~/"); !ok || !cleanRelative(rel) || !plainPath.MatchString(rel) {
				p.add("%s.reads[%d] %q is not a file of the agents' home (~/REL, a clean plain path: letters, digits, '.', '_', '-' and '/')", at, j, r)
			}
		}
	}
}

func optionPlaceholders(value string, options map[string]Option) error {
	for _, m := range placeholderRe.FindAllStringSubmatch(value, -1) {
		name, ok := strings.CutPrefix(m[1], "options.")
		if !ok {
			return fmt.Errorf("{{%s}}: only {{options.NAME}} fills a URL", m[1])
		}
		if _, ok := lookupOption(options, name); !ok {
			return fmt.Errorf("{{%s}} names no option", m[1])
		}
	}
	return nil
}

// ProbeURL fills a URL provider's placeholders and holds the result to the loopback: an option cannot make it another
// host ("80@example.com").
func ProbeURL(raw string, options map[string]any) (string, error) {
	filled, err := Fill(raw, Values{Options: options})
	if err != nil {
		return "", err
	}
	u, err := url.Parse(filled)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		return "", fmt.Errorf("%s is not a URL of the box's loopback (http://127.0.0.1:PORT/…)", filled)
	}
	return filled, nil
}

// Values fill {{options.NAME}}, {{agents.home}} and {{agents.uid}}.
type Values struct {
	Options map[string]any
	Home    string
	UID     string
}

// Fill replaces the placeholders it can; the first it cannot is the error.
func Fill(text string, v Values) (string, error) {
	var bad error
	out := placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		name := strings.TrimSpace(m[2 : len(m)-2])
		switch {
		case name == "agents.home" && v.Home != "":
			return v.Home
		case name == "agents.uid" && v.UID != "":
			return v.UID
		case strings.HasPrefix(name, "options."):
			if s, ok := Lookup(v.Options, strings.TrimPrefix(name, "options.")); ok {
				return s
			}
		}
		if bad == nil {
			bad = fmt.Errorf("{{%s}} has no value", name)
		}
		return m
	})
	return out, bad
}
