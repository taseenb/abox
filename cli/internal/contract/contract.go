// Package contract reads abox's service contracts.
//
// A contract (contract.json) names a service one extension provides and the core uses: its operations (each a list of
// [METHOD, PATH] routes), whether one provider serves a box or all of them (single, multi), and the risk of providing
// it. Contracts are first-party, NAME@MAJOR, in the release's contracts/ folder. Every contract has the operation
// health, GET /health. Its facts: the transport (a socket systemd holds, its consumers in the group abox-SLUG, or a
// URL on the loopback), its revision (1 and up, raised when an operation is added within the major) and the optional
// operations, those a provider may lack (one built for an older revision).
package contract

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/jsonx"
)

const (
	// File is a contract's file: REGISTRY/NAME@MAJOR/contract.json for a first-party one.
	File = "contract.json"
	// RegistryDir: the first-party contracts' folder (repository root, /opt/abox/contracts).
	RegistryDir = "contracts"

	// Health is the operation every contract has, HealthRoute its one route.
	Health = "health"

	Single = "single"
	Multi  = "multi"

	// Socket: the provider is handed a socket systemd holds (/run/abox-svc/SLUG/ID.sock), its consumers in Group.
	Socket = "socket"
	// URL: the provider serves the box's loopback (provides.K.url).
	URL = "url"
	// GroupPrefix: a socket contract's group is GroupPrefix + its slug (abox-trigger-1).
	GroupPrefix = "abox-"
)

// Transports are a contract's transports.
var Transports = []string{Socket, URL}

// HealthRoute is health's one route.
var HealthRoute = Route{Method: "GET", Path: "/health"}

// Methods are the methods a route may name, in capitals. HEAD, OPTIONS and the others are never an operation's.
var Methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// RiskLevels are a contract risk's levels, ext.Risk's.
var RiskLevels = []string{"low", "elevated", "root-equivalent"}

// AgentsAccount: provider_account when the provider runs as the agents; none means a system service.
const AgentsAccount = "agents"

// The bounds of a contract's file: an outside extension's is untrusted.
const (
	nameMax       = 32
	textMax       = 200
	pathMax       = 256
	operationsMax = 64
	routesMax     = 32
)

var (
	baseNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	majorPattern    = regexp.MustCompile(`^[1-9][0-9]{0,2}$`)
	// an operation's name
	wordPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

// Name is a contract's versioned name, NAME@MAJOR.
type Name struct {
	Base  string
	Major int
}

// ParseName reads NAME@MAJOR: lowercase dash-joined words, a letter first, 32 at most; MAJOR 1-999.
func ParseName(s string) (Name, error) {
	base, major, ok := strings.Cut(s, "@")
	if !ok || !majorPattern.MatchString(major) {
		return Name{}, fmt.Errorf("contract name %q is not NAME@MAJOR, with MAJOR from 1 to 999", s)
	}
	if !baseNamePattern.MatchString(base) || len(base) > nameMax {
		return Name{}, fmt.Errorf("contract name %q: %q is not lowercase letters and digits in words joined by single dashes (a letter first, %d at most)", s, base, nameMax)
	}
	n, _ := strconv.Atoi(major)
	return Name{Base: base, Major: n}, nil
}

func (n Name) String() string { return fmt.Sprintf("%s@%d", n.Base, n.Major) }

// Slug is the name in a unit's, a file's and a group's name: @ becomes - (memory-1, repo-host-1).
func (n Name) Slug() string { return fmt.Sprintf("%s-%d", n.Base, n.Major) }

// Route is one [METHOD, PATH] of an operation. A segment * matches one request segment, a last ** one or more; any
// other is literal (letters, digits and - . _ ~ ! $ & ' ( ) + , = : @), matched exactly.
type Route struct {
	Method string
	Path   string
}

func (r Route) String() string { return r.Method + " " + r.Path }

// Risk: a level and its consent line (risk.provide); its fields are ext.RiskReason's.
type Risk struct {
	Level string
	Text  string
}

// Contract is a contract's file, parsed and checked (Parse).
type Contract struct {
	Name       Name
	Summary    string
	Binding    string // Single or Multi
	Operations map[string][]Route
	// Risk: what providing it allows (risk.provide); a core contract's is zero
	Risk Risk
	// ConsumeRisk: what consuming a core contract allows (risk.consume); an extension's contract's is zero
	ConsumeRisk Risk
	// ProviderAccount: AgentsAccount, or "" (the file's provider_account)
	ProviderAccount string
	// ProvidedBy: Core, or "" (an extension provides it; the file's provided_by)
	ProvidedBy string
	// Transport: Socket or URL
	Transport string
	// Group: a socket contract's consumers' group (GroupPrefix + slug); "" for a URL contract
	Group string
	// Revision: 1 and up, raised when the contract gains an operation within its major
	Revision int
	// Optional: the operations a provider may lack (one built for an older revision), never health
	Optional []string
}

// HasOptional: op is one of c's optional operations.
func (c *Contract) HasOptional(op string) bool { return slices.Contains(c.Optional, op) }

// fileForm: what jsonx.Strict decodes (every key known, none twice or in another case).
type fileForm struct {
	Name       string                `json:"name"`
	Summary    string                `json:"summary"`
	Binding    string                `json:"binding"`
	Operations map[string][][]string `json:"operations"`
	Risk       risksForm             `json:"risk"`
	// ProviderAccount: "agents" or no key
	ProviderAccount string `json:"provider_account"`
	// ProvidedBy: "core" or no key (an extension provides it)
	ProvidedBy string   `json:"provided_by"`
	Transport  string   `json:"transport"`
	Group      string   `json:"group"`
	Revision   int      `json:"revision"`
	Optional   []string `json:"optional"`
}

// risksForm: an extension's contract has provide, a core contract consume (checkRisks); absent is nil.
type risksForm struct {
	Provide *riskForm `json:"provide"`
	Consume *riskForm `json:"consume"`
}

type riskForm struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// ParseError is a contract file's refusal: its problems, keys in the format's order.
type ParseError struct {
	File     string
	Problems []string
}

func (e *ParseError) Error() string { return e.File + ": " + strings.Join(e.Problems, "; ") }

// Parse reads a contract's file strictly (file names it in the problems): every key known, none twice or in another
// case, nothing after the object; a valid name; a summary; binding single or multi; named operations with routes (none
// twice), health exactly GET /health and no other route matching it; risk.provide (risk.consume for a core contract)
// with a known level and a text line; provider_account, when given, the agents'; provided_by, when given, core; transport socket (with group abox-SLUG) or url (no group); revision 1 or
// more; optional, when given, operations of the contract other than health, none twice.
func Parse(data []byte, file string) (*Contract, error) {
	var f fileForm
	if err := jsonx.Strict(data, &f); errors.Is(err, jsonx.ErrTrailing) {
		return nil, &ParseError{File: file, Problems: []string{"data after the contract"}}
	} else if err != nil {
		return nil, &ParseError{File: file, Problems: []string{strings.TrimPrefix(err.Error(), "json: ")}}
	}
	var p []string
	add := func(format string, args ...any) { p = append(p, fmt.Sprintf(format, args...)) }
	c := &Contract{Summary: f.Summary, Binding: f.Binding, Operations: map[string][]Route{},
		ProviderAccount: f.ProviderAccount, ProvidedBy: f.ProvidedBy, Transport: f.Transport, Group: f.Group,
		Revision: f.Revision, Optional: f.Optional}
	if n, err := ParseName(f.Name); err != nil {
		add("name: %v", err)
	} else {
		c.Name = n
	}
	checkFacts(add, f, c.Name)
	if why := textProblem(f.Summary); why != "" {
		add("summary %s", why)
	}
	if f.Binding != Single && f.Binding != Multi {
		add("binding %q is not %q or %q", f.Binding, Single, Multi)
	}
	if f.ProviderAccount != "" && f.ProviderAccount != AgentsAccount {
		add("provider_account %q is not %q (or no key)", f.ProviderAccount, AgentsAccount)
	}
	checkOperations(add, f.Operations, c.Operations)
	checkOptional(add, f.Optional, f.Operations)
	c.Risk, c.ConsumeRisk = checkRisks(add, f)
	if len(p) > 0 {
		return nil, &ParseError{File: file, Problems: p}
	}
	return c, nil
}

// checkFacts: the transport, its group and the revision.
func checkFacts(add func(string, ...any), f fileForm, n Name) {
	switch f.Transport {
	case Socket:
		if want := GroupPrefix + n.Slug(); n.Base != "" && f.Group != want {
			add("group %q is not %q, a socket contract's (%s and its slug)", f.Group, want, GroupPrefix)
		}
	case URL:
		if f.Group != "" {
			add("group %q: a url contract has no group (no key)", f.Group)
		}
	case "":
		add("transport is missing: give %s", orList(quoted(Transports)))
	default:
		add("transport %q is not %s", f.Transport, orList(quoted(Transports)))
	}
	if f.Revision < 1 {
		add("revision is missing or below 1: give the contract's revision, 1 for its first")
	}
}

// checkOptional: each optional operation is one of ops, never health, none twice.
func checkOptional(add func(string, ...any), optional []string, ops map[string][][]string) {
	seen := map[string]bool{}
	for i, op := range optional {
		switch _, ok := ops[op]; {
		case op == Health:
			add("optional[%d]: %s is every provider's, never optional", i, Health)
		case !ok:
			add("optional[%d]: %q is not one of the contract's operations", i, op)
		case seen[op]:
			add("optional[%d]: %q is given twice", i, op)
		}
		seen[op] = true
	}
}

func quoted(items []string) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = strconv.Quote(s)
	}
	return out
}

func checkOperations(add func(string, ...any), ops map[string][][]string, out map[string][]Route) {
	if len(ops) > operationsMax {
		add("operations: %d, %d at most", len(ops), operationsMax)
		return
	}
	if _, ok := ops[Health]; !ok {
		add("operations: no %s (every contract has %s: [[%q, %q]])", Health, Health, HealthRoute.Method, HealthRoute.Path)
	}
	seen := map[Route]string{}
	healthSegs := segmentsOf(HealthRoute.Path)
	for _, name := range sortedKeys(ops) {
		routes := ops[name]
		at := "operations." + name
		if !wordPattern.MatchString(name) {
			add("operations: %q is not an operation's name (lowercase letters, digits, _ and -, a letter first, 32 at most)", name)
			continue
		}
		switch {
		case len(routes) == 0:
			add("%s has no route", at)
		case len(routes) > routesMax:
			add("%s: %d routes, %d at most", at, len(routes), routesMax)
			continue
		}
		for i, pair := range routes {
			if len(pair) != 2 {
				add(`%s[%d] is not a route ["METHOD", "/PATH"]`, at, i)
				continue
			}
			r := Route{Method: pair[0], Path: pair[1]}
			pr, err := compile(r)
			if err != nil {
				add("%s[%d]: %v", at, i, err)
				continue
			}
			if other, twice := seen[r]; twice {
				add("%s[%d]: %s is given twice (also %s's)", at, i, r, other)
				continue
			}
			seen[r] = name
			out[name] = append(out[name], r)
			if name != Health && pr.matches(HealthRoute.Method, healthSegs) {
				add("%s[%d]: %s matches %s, which is %s's alone", at, i, r, HealthRoute, Health)
			}
		}
		if name == Health && (len(routes) != 1 || len(routes[0]) != 2 || (Route{routes[0][0], routes[0][1]}) != HealthRoute) {
			add("%s must be [[%q, %q]]", at, HealthRoute.Method, HealthRoute.Path)
		}
	}
}

// textProblem: why a summary or consent line is refused ("" when not): one line, 200 characters at most.
func textProblem(s string) string {
	switch {
	case strings.TrimSpace(s) == "":
		return "is empty"
	case !utf8.ValidString(s):
		return "is not UTF-8"
	case strings.IndexFunc(s, unicode.IsControl) >= 0:
		return "is not one line of text (it holds a control character)"
	case utf8.RuneCountInString(s) > textMax:
		return fmt.Sprintf("has %d characters (%d at most)", utf8.RuneCountInString(s), textMax)
	}
	return ""
}

// Load reads the first-party contract name from the registry; its file must parse and name it.
func Load(read func(string) ([]byte, error), registry, name string) (*Contract, error) {
	n, err := ParseName(name)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(registry, n.String(), File)
	data, err := read(file)
	if err != nil {
		return nil, fmt.Errorf("contract %s: %w", n, err)
	}
	c, err := Parse(data, file)
	if err != nil {
		return nil, err
	}
	if c.Name != n {
		return nil, &ParseError{File: file, Problems: []string{fmt.Sprintf("name %s is not its folder's (%s)", c.Name, n)}}
	}
	return c, nil
}

// pattern: a compiled route (a trailing ** left out, rest set).
type pattern struct {
	method string
	segs   []string
	rest   bool
}

// compile checks a route: a method of Methods; segments *, a last **, or literals (never . or ..); 256 at most.
func compile(r Route) (pattern, error) {
	if !slices.Contains(Methods, r.Method) {
		return pattern{}, fmt.Errorf("method %q is not %s, in capital letters", r.Method, orList(Methods))
	}
	p := r.Path
	switch {
	case !strings.HasPrefix(p, "/"):
		return pattern{}, fmt.Errorf("path %q does not start with /", p)
	case len(p) > pathMax:
		return pattern{}, fmt.Errorf("path %q has %d characters, more than the limit of %d", p, len(p), pathMax)
	}
	out := pattern{method: r.Method}
	segs := segmentsOf(p)
	for i, s := range segs {
		switch {
		case s == "":
			return pattern{}, fmt.Errorf("path %q has an empty segment (// or a trailing /)", p)
		case s == "**" && i == len(segs)-1:
			out.rest = true
			continue
		case s == "**":
			return pattern{}, fmt.Errorf("path %q: ** may only be the last segment", p)
		case s == "*":
		case s == "." || s == "..":
			return pattern{}, fmt.Errorf("path %q has a %s segment", p, s)
		default:
			for j := 0; j < len(s); j++ {
				if !literalChar(s[j]) {
					r, _ := utf8.DecodeRuneInString(s[j:])
					return pattern{}, fmt.Errorf("path %q: %q is not a literal segment's character (letters, digits, - . _ ~ ! $ & ' ( ) + , = : @; * and ** alone)", p, r)
				}
			}
		}
		out.segs = append(out.segs, s)
	}
	return out, nil
}

func segmentsOf(p string) []string {
	if p == "/" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(p, "/"), "/")
}

// matches: the route takes the method and segments (literals compared case-insensitively).
func (p pattern) matches(method string, segs []string) bool {
	if method != p.method {
		return false
	}
	if n := len(p.segs); (p.rest && len(segs) <= n) || (!p.rest && len(segs) != n) {
		return false
	}
	for i, s := range p.segs {
		switch {
		case s == "*":
		case !strings.EqualFold(s, segs[i]):
			return false
		}
	}
	return true
}

func literalChar(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-._~!$&'()+,=:@", c) >= 0
}

func orList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
