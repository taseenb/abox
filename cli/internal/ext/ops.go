package ext

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/box"
)

// An extension's admin operations: declared in its manifest, shown at consent, asked by an admin as ID.NAME; each runs
// as the extension, in its sandbox, with only the credentials it lists. Its privileged effects are typed requests in
// its answer (seal its own supplied credential, set its own option) that the root helper checks against the
// declarations. Same rules for every extension.

const (
	OpsMax           = 16
	OpSummaryMax     = 120
	OpTimeoutDefault = 60
	OpTimeoutMax     = 900
	OpOriginsMax     = 4
	OpArgsMax        = 16
	OpArgMaxLen      = 4096
	// OpAnswerMax: an op's stdout at most; more is refused and nothing applied.
	OpAnswerMax = 1 << 20
	OpKeepMax   = 4 << 10
)

// OpArgTypes: an op's argument types; a secret goes on stdin only, never on argv, in the audit or a log.
var OpArgTypes = []string{"string", "number", "boolean", "secret"}

// TestOp: the op auth.test runs to test the extension's credentials (a plain read).
const TestOp = "test"

// AdminOp is one declared admin operation.
type AdminOp struct {
	Summary     string           `json:"summary" schema:"required"`
	Run         []string         `json:"run,omitempty"`
	Write       bool             `json:"write,omitempty"`
	Sensitive   bool             `json:"sensitive,omitempty"`
	Args        map[string]OpArg `json:"args,omitempty"`
	Credentials []string         `json:"credentials,omitempty"`
	Network     bool             `json:"network,omitempty"`
	TimeoutS    int              `json:"timeout_s,omitempty"`
	Seals       []string         `json:"seals,omitempty"`
	Sets        []string         `json:"sets,omitempty"`
	Handoff     *OpHandoff       `json:"handoff,omitempty"`
	Callback    bool             `json:"callback,omitempty"`
}

type OpArg struct {
	Type        string   `json:"type" schema:"required"`
	Description string   `json:"description" schema:"required"`
	Enum        []string `json:"enum,omitempty"`
	Pattern     string   `json:"pattern,omitempty"`
	MaxLen      int      `json:"max_len,omitempty"`
}

// OpHandoff: the op answers a browser form; Callback names its callback op, Origins the https origins the form may go
// to.
type OpHandoff struct {
	Callback string   `json:"callback" schema:"required"`
	Origins  []string `json:"origins" schema:"required"`
}

// opShells: first words an op's run may not have (no shell in run).
var opShells = []string{"sh", "bash", "dash", "zsh", "ksh", "mksh", "fish", "busybox", "env"}

var opPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// Timeout: the op's bound in seconds.
func (o AdminOp) Timeout() int {
	if o.TimeoutS > 0 {
		return o.TimeoutS
	}
	return OpTimeoutDefault
}

// Audited: every call is audited: a write, or an op whose answer may seal or set.
func (o AdminOp) Audited() bool { return o.Write || len(o.Seals) > 0 || len(o.Sets) > 0 }

func (m *Manifest) OpNames() []string { return sortedKeys(m.Ops) }

// OpName: ID.NAME.
func OpName(id, name string) string { return id + "." + name }

// SplitOpName: ID and NAME of an op's catalog name; ok false otherwise.
func SplitOpName(full string) (id, name string, ok bool) {
	id, name, ok = strings.Cut(full, ".")
	return id, name, ok && idPattern.MatchString(id) && opPattern.MatchString(name)
}

var coreNamespaces func() []string

// SetCoreNamespaces gives the manifest rules the core catalog's namespaces: an extension id equal to one is refused.
func SetCoreNamespaces(list func() []string) { coreNamespaces = list }

// CoreNamespaces: the core catalog's namespaces, none when not given.
func CoreNamespaces() []string {
	if coreNamespaces == nil {
		return nil
	}
	return coreNamespaces()
}

func (m *Manifest) checkOps(p *problems, has Payload) {
	if len(m.Ops) > 0 && slices.Contains(CoreNamespaces(), m.ID) {
		p.add("id %q is a namespace of abox's own operations (%s.*). Choose another id", m.ID, m.ID)
	}
	if len(m.Ops) > OpsMax {
		p.add("ops: %d operations (%d at most)", len(m.Ops), OpsMax)
	}
	named := map[string]string{} // callback op -> the op whose hand-off names it
	for _, name := range m.OpNames() {
		if h := m.Ops[name].Handoff; h != nil {
			named[h.Callback] = name
		}
	}
	for _, name := range m.OpNames() {
		o, at := m.Ops[name], "ops."+name
		if !opPattern.MatchString(name) {
			p.add("ops: %q is not an operation's name (lowercase letters, digits and _, a letter first, 32 at most)", name)
		}
		switch s := o.Summary; {
		case strings.TrimSpace(s) == "":
			p.add("%s.summary is empty", at)
		case strings.ContainsAny(s, "\r\n") || strings.IndexFunc(s, isControl) >= 0:
			p.add("%s.summary is one line, no control character", at)
		case utf8.RuneCountInString(s) > OpSummaryMax:
			p.add("%s.summary has more than %d characters", at, OpSummaryMax)
		}
		switch {
		case o.Run == nil && m.Entry == "":
			p.add("%s", noEntry(at, "run"))
		case o.Run != nil:
			m.checkCommand(p, at+".run", o.Run, has, nil, false)
		}
		if len(o.Run) > 0 && slices.Contains(opShells, path.Base(o.Run[0])) {
			p.add("%s.run: %q is a shell. An op runs its own program with its words as they are", at, o.Run[0])
		}
		for i, w := range o.Run {
			if strings.Contains(w, "$") {
				p.add("%s.run[%d]: a $ belongs to a shell, and an op's words reach the program as they are. Give its arguments in args", at, i)
			}
		}
		if o.TimeoutS < 0 || o.TimeoutS > OpTimeoutMax {
			p.add("%s.timeout_s must be 1-%d seconds", at, OpTimeoutMax)
		}
		m.checkOpArgs(p, at, o.Args)
		for _, c := range o.Credentials {
			if _, ok := m.Credentials[c]; !ok {
				p.add("%s.credentials: %q is not one of the extension's credentials", at, c)
			}
		}
		for _, c := range o.Seals {
			if cr, ok := m.Credentials[c]; !ok || !cr.Supplied {
				p.add("%s.seals: %q is not one of the extension's supplied credentials", at, c)
			}
		}
		for _, k := range o.Sets {
			if _, ok := m.Options[k]; !ok {
				p.add("%s.sets: %q is not one of the extension's options", at, k)
			}
		}
		if o.Handoff != nil {
			m.checkHandoff(p, at, o)
		}
		if o.Callback {
			switch {
			case named[name] == "":
				p.add("%s.callback: no op's handoff names %s, and only its hand-off asks a callback", at, name)
			case o.Write || o.Sensitive || o.Handoff != nil || len(o.Args) > 0:
				p.add("%s.callback: a callback takes no args and is no write, sensitive or hand-off op (the hand-off's begin op is)", at)
			}
		}
		if name == TestOp && (o.Audited() || o.Sensitive || o.Callback || o.Handoff != nil) {
			p.add("%s: auth.test runs the op named %s for any caller, so that op must be a read that seals and sets nothing, not a sensitive, callback or hand-off op", at, TestOp)
		}
	}
}

func (m *Manifest) checkOpArgs(p *problems, at string, args map[string]OpArg) {
	if len(args) > OpArgsMax {
		p.add("%s.args: %d arguments (%d at most)", at, len(args), OpArgsMax)
	}
	for _, name := range sortedKeys(args) {
		a, aat := args[name], at+".args."+name
		if !opPattern.MatchString(name) {
			p.add("%s.args: %q is not an argument's name (lowercase letters, digits and _, a letter first)", at, name)
		}
		if !slices.Contains(OpArgTypes, a.Type) {
			p.add("%s.type must be one of %s", aat, strings.Join(OpArgTypes, ", "))
		}
		if strings.TrimSpace(a.Description) == "" {
			p.add("%s.description is empty", aat)
		}
		if (len(a.Enum) > 0 || a.Pattern != "" || a.MaxLen != 0) && a.Type != "string" && a.Type != "secret" {
			p.add("%s: enum, pattern and max_len are a string's", aat)
		}
		if len(a.Enum) > 0 && a.Type == "secret" {
			p.add("%s.enum: a secret has no enum", aat)
		}
		if a.Pattern != "" {
			if _, err := regexp.Compile(a.Pattern); err != nil {
				p.add("%s.pattern is not a regular expression", aat)
			}
		}
		if a.MaxLen < 0 || a.MaxLen > OpArgMaxLen {
			p.add("%s.max_len must be 1-%d", aat, OpArgMaxLen)
		}
	}
}

func (m *Manifest) checkHandoff(p *problems, at string, o AdminOp) {
	h := o.Handoff
	if cb, ok := m.Ops[h.Callback]; !ok || !cb.Callback {
		p.add("%s.handoff.callback: %q is not one of the extension's ops with callback: true", at, h.Callback)
	}
	if !o.Write || o.Callback {
		p.add("%s.handoff: a hand-off's op is a write, never a callback", at)
	}
	switch {
	case len(h.Origins) == 0:
		p.add("%s.handoff.origins is empty. Name the https origins the form goes to", at)
	case len(h.Origins) > OpOriginsMax:
		p.add("%s.handoff.origins: %d origins (%d at most)", at, len(h.Origins), OpOriginsMax)
	}
	for _, origin := range h.Origins {
		if err := checkOrigin(origin); err != nil {
			p.add("%s.handoff.origins: %q %v", at, origin, err)
		}
	}
}

// checkOrigin: an https origin: no wildcard, user, path, query or fragment.
func checkOrigin(origin string) error {
	u, err := url.Parse(origin)
	switch {
	case err != nil || u.Host == "":
		return errors.New("is not an origin (https://HOST)")
	case u.Scheme != "https":
		return errors.New("is not https")
	case strings.Contains(u.Host, "*"):
		return errors.New("is a wildcard")
	case u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(origin, "/"):
		return errors.New("is not an origin alone (https://HOST, no path)")
	}
	return nil
}

// OriginOf: a URL's https origin, "" when none.
func OriginOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// OpLines: the consent's lines of m's ops, then of its word and setup (CommandLines).
func (m *Manifest) OpLines() []string {
	if len(m.Ops) == 0 {
		return m.CommandLines()
	}
	out := []string{"Admin operations (asked by an admin from the CLI, the web or this extension's page; each runs as the extension):"}
	for _, name := range m.OpNames() {
		o := m.Ops[name]
		kind := "read"
		switch {
		case o.Callback:
			kind = "callback"
		case o.Write:
			kind = "write"
		}
		var what []string
		if len(o.Credentials) > 0 {
			what = append(what, "credentials: "+strings.Join(o.Credentials, ", "))
		}
		if len(o.Seals) > 0 {
			what = append(what, "seals "+strings.Join(o.Seals, ", "))
		}
		if len(o.Sets) > 0 {
			what = append(what, "sets "+strings.Join(o.Sets, ", "))
		}
		if o.Handoff != nil {
			what = append(what, "sends your browser to "+strings.Join(o.Handoff.Origins, ", "))
		}
		if o.Network {
			what = append(what, "network")
		}
		line := fmt.Sprintf("  %-20s %-8s %s", OpName(m.ID, name), kind, o.Summary)
		if len(what) > 0 {
			line += "   " + strings.Join(what, "; ")
		}
		out = append(out, line)
	}
	return append(out, m.CommandLines()...)
}

// OpCatalogEntry: what the web server knows of an op (/etc/abox/ext-ops.json): never its run or credentials.
type OpCatalogEntry struct {
	Write     bool   `json:"write"`
	Sensitive bool   `json:"sensitive"`
	TimeoutS  int    `json:"timeout_s"`
	Handoff   string `json:"handoff,omitempty"`
	Callback  bool   `json:"callback,omitempty"`
}

// OpsFile: the installed extensions' ops for the web server.
const OpsFile = "ext-ops.json"

// OpCatalog: m's ops as the web server's allow-list rows, by catalog name.
func (m *Manifest) OpCatalog() map[string]OpCatalogEntry {
	out := map[string]OpCatalogEntry{}
	for _, name := range m.OpNames() {
		o := m.Ops[name]
		e := OpCatalogEntry{Write: o.Audited(), Sensitive: o.Sensitive, TimeoutS: o.Timeout(), Callback: o.Callback}
		if o.Handoff != nil {
			e.Handoff = OpName(m.ID, o.Handoff.Callback)
		}
		out[OpName(m.ID, name)] = e
	}
	return out
}

// DecodeOpArgs checks an op's arguments strictly against its declared args.
// The error never holds a value.
func DecodeOpArgs(o AdminOp, args map[string]any) error {
	for _, k := range sortedKeys(args) {
		a, ok := o.Args[k]
		if !ok {
			return fmt.Errorf("%s is not one of the operation's arguments", strconv.Quote(k))
		}
		v := args[k]
		switch a.Type {
		case "string", "secret":
			s, isString := v.(string)
			if !isString {
				return fmt.Errorf("%s is not a string", k)
			}
			if a.Type == "string" && strings.IndexFunc(s, isControl) >= 0 {
				return fmt.Errorf("%s holds a control character", k)
			}
			limit := a.MaxLen
			if limit == 0 {
				limit = OpArgMaxLen
			}
			if len(s) > limit {
				return fmt.Errorf("%s is longer than %d bytes", k, limit)
			}
			if len(a.Enum) > 0 && !slices.Contains(a.Enum, s) {
				return fmt.Errorf("%s is not one of %s", k, strings.Join(a.Enum, ", "))
			}
			if a.Pattern != "" {
				if re, err := regexp.Compile(a.Pattern); err != nil || !re.MatchString(s) {
					if a.Description != "" {
						return fmt.Errorf("%s does not match its pattern: %s", k, a.Description)
					}
					return fmt.Errorf("%s does not match its pattern", k)
				}
			}
		case "number":
			if _, ok := number(v); !ok {
				return fmt.Errorf("%s is not a number", k)
			}
		case "boolean":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("%s is not a boolean", k)
			}
		}
	}
	return nil
}

func (o AdminOp) SecretArgs() []string {
	var out []string
	for _, k := range sortedKeys(o.Args) {
		if o.Args[k].Type == "secret" {
			out = append(out, k)
		}
	}
	return out
}

// CheckOptionValue: v fits m's option key.
func (m *Manifest) CheckOptionValue(key string, v any) error {
	o, ok := m.Options[key]
	if !ok {
		return fmt.Errorf("%s is not one of the extension's options", key)
	}
	return checkValue(o, v)
}

// OpUnitPrefix: abox-op-ID_NAME-RAND. Every transient unit follows its id with "_", which no id holds, so one id's unit
// pattern never matches another's (git and git-hub).
func OpUnitPrefix(id, name string) string {
	return "abox-op-" + id + "_" + name + "-"
}

// OpArgv: the op's run (default: the runner calling ops.NAME), filled as a service's words.
func (m *Manifest) OpArgv(name string, in RenderInput) ([]string, error) {
	o, ok := m.Ops[name]
	if !ok {
		return nil, fmt.Errorf("%s has no op %s", m.ID, name)
	}
	r := renderer{m: m, in: in, at: m.ID + ": ops." + name}
	if o.Run == nil {
		return r.argv("run", m.implied(KindOp, name))
	}
	return r.argv("run", o.Run)
}

// OpProperties: op name's transient unit: the extension's own account and sandbox as its services have them, the op's
// credentials only, its network and bound. credstore is the sealed credentials' folder.
func (m *Manifest) OpProperties(name, unit string, s Sandbox, credstore string) []string {
	o := m.Ops[name]
	out := []string{"DynamicUser=yes", "User=" + m.ID, "RuntimeDirectory=" + m.ID, "RuntimeDirectoryMode=0700",
		// the services share /run/ID: an op's unit ending must not remove it
		"RuntimeDirectoryPreserve=yes"}
	if m.StateDir() != "" {
		out = append(out, "StateDirectory="+m.ID, "StateDirectoryMode=0700")
	}
	if m.Capabilities != nil && m.Capabilities.Docker != nil {
		out = append(out, "SupplementaryGroups=docker")
	}
	for _, c := range o.Credentials {
		out = append(out, "LoadCredentialEncrypted="+c+":"+path.Join(credstore, box.CredentialFile(c)))
	}
	out = append(out, "KillMode=mixed", "SyslogIdentifier=abox-op-"+m.ID, SandboxUMask)
	out = append(out, s.lines(m, unit, o.Network, len(o.Credentials) > 0, true)...)
	return append(out, "RuntimeMaxSec="+strconv.Itoa(o.Timeout()))
}
