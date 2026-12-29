package box

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The admin's configuration, schema 4. Validate is the CLI's one validator (cli/testdata/config-vectors.json).

type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// UserinfoMessage refuses a base URL with userinfo, the one way a key could reach config.json; it never echoes it.
const UserinfoMessage = "has a user or password in it. Remove it, and seal the provider's key instead"

func URLHasUserinfo(s string) bool {
	_, rest, ok := strings.Cut(s, "://")
	if !ok {
		return false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	return strings.Contains(rest, "@")
}

func NormalPath(path string) string {
	if path == "" {
		return ""
	}
	parts := strings.Split(path, ".")
	var out strings.Builder
	for i, part := range parts {
		if _, err := strconv.Atoi(part); err == nil && i > 0 {
			out.WriteString("[" + part + "]")
			continue
		}
		if i > 0 {
			out.WriteByte('.')
		}
		out.WriteString(part)
	}
	return out.String()
}

func ProblemOf(line string) Problem {
	if path, message, ok := strings.Cut(line, ": "); ok && path != "" && !strings.ContainsAny(path, " \t") {
		return Problem{Path: NormalPath(path), Message: message}
	}
	return Problem{Message: line}
}

var LimitKeys = []string{"max_fix_loops", "max_cost_per_run_usd", "max_cost_per_day_usd", "trail_retention_days", "trail_max_mb", "max_parallel_runs", "max_builders_per_run", "stall_min", "stall_nudge", "max_run_min", "max_sessions", "max_question_rounds"}

var LimitDefaults = map[string]any{"max_fix_loops": 2, "max_cost_per_run_usd": 2, "max_cost_per_day_usd": 15,
	"trail_retention_days": 30, "trail_max_mb": 1024, "max_parallel_runs": "auto", "max_builders_per_run": 1,
	"stall_min": DefaultStallMin, "stall_nudge": true, "max_run_min": 0, "max_sessions": DefaultMaxSessions,
	"max_question_rounds": DefaultMaxQuestionRounds}

// The slug rule: owner/name, no "." or ".." name, no ".git" suffix (runner's isRepoSlug, pinned by the vectors).
var (
	repoOwner = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z0-9]+)*$`)
	repoName  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func ValidRepoSlug(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	return ok && len(owner) <= 39 && repoOwner.MatchString(owner) &&
		len(name) <= 100 && repoName.MatchString(name) && name != "." && name != ".." &&
		!strings.HasSuffix(strings.ToLower(name), ".git")
}

// The patterns end at the end of the text (RE2's `$`), so a final line feed is refused, as the runner does.

// space is what a model reference may not contain: Unicode White_Space and the BOM (RE2's `\s` is ASCII only).
const space = `\t\n\v\f\r \x{85}\x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}`

var (
	mentionPrefix  = regexp.MustCompile(`^/[a-z][a-z0-9_-]*$`)
	modelRef       = regexp.MustCompile(`^[^/#` + space + `]+/[^/#` + space + `][^#` + space + `]*(?:#[A-Za-z0-9._-]+)?$`)
	envName        = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	reservedPrefix = regexp.MustCompile(`^(LD_|ABOX_|NODE_|XDG_)`)
	extensionID    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

	// ContractName is NAME@MAJOR; contract.ParseName is the exact rule (it also bounds NAME to 32 characters).
	ContractName = regexp.MustCompile(`^[a-z](-?[a-z0-9]){0,31}@[1-9][0-9]{0,2}$`)
)

// reservedEnv are the names a provider may never claim as its credential variable: the server wrapper exports the model
// key under each declared name and the runner strips each from child environments.
var reservedEnv = map[string]bool{
	"PATH": true, "HOME": true, "SHELL": true, "USER": true, "LOGNAME": true, "PWD": true, "TMPDIR": true, "LANG": true,
	"TERM": true, "CREDENTIALS_DIRECTORY": true, "GH_TOKEN": true, "GITHUB_TOKEN": true, "GH_ENTERPRISE_TOKEN": true,
}

var Roles = []string{"triage", "lead", "builder", "reviewer", "explorer"}

func ValidRole(name string) bool {
	for _, r := range Roles {
		if r == name {
			return true
		}
	}
	return false
}

// CoreReservedEnv: the core's reserved prefixes and fixed names, sorted; a harness's env_prefixes may not overlap them.
func CoreReservedEnv() (prefixes, names []string) {
	names = make([]string, 0, len(reservedEnv))
	for n := range reservedEnv {
		names = append(names, n)
	}
	sort.Strings(names)
	return []string{"ABOX_", "LD_", "NODE_", "XDG_"}, names
}

// isReservedEnv: the core's own names and prefixes; a harness's (its manifest's env_prefixes) are HarnessEnvReserved's.
func isReservedEnv(name string) bool {
	return reservedPrefix.MatchString(name) || reservedEnv[name]
}

// ProviderKeyVar: ID_API_KEY (upper case, - as _), the one name under a harness's env_prefixes a provider may export.
func ProviderKeyVar(id string) string {
	return strings.ToUpper(strings.ReplaceAll(id, "-", "_")) + "_API_KEY"
}

// HarnessEnvReserved: name starts with one of the harnesses' env_prefixes, so a provider or a repository may not
// export it: it could redirect the harness's traffic or configuration. The one exception is a key variable: a
// provider's own (ProviderKeyVar), and for a repository value (provider "") PREFIX_API_KEY or one of keys (a key the
// secrets catalog names, which the repository's code calls through the secrets proxy). runner/src/config.ts
// harnessEnvReserved is the same rule (cli/testdata/env-name-vectors.json).
func HarnessEnvReserved(name, provider string, prefixes, keys []string) bool {
	under, own := false, false
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			under = true
		}
		if name == p+"API_KEY" {
			own = true
		}
	}
	switch {
	case !under:
		return false
	case provider != "":
		return name != ProviderKeyVar(provider)
	}
	return !own && !slices.Contains(keys, name)
}

// providerEnvReserved: provider id may not export name (isReservedEnv, a repo host's prefix, or a harness's prefix that
// is not its own key).
func providerEnvReserved(id, name string) bool {
	return isReservedEnv(name) || RepoHostEnvReserved(name, RepoHostEnvPrefixes()) ||
		HarnessEnvReserved(name, id, HarnessEnvPrefixes(), nil)
}

// RepoHostEnvPrefixes: the release's repo hosts' env_prefixes (provides.repo-host@1.env_prefixes), sorted, once each:
// added to the core's fixed names and prefixes, never replacing them. A host whose names are the fixed ones
// declares none.
func RepoHostEnvPrefixes() []string { return slices.Clone(Harnesses().RepoHostEnvPrefixes) }

// RepoHostEnvReserved: name starts with one of a repo host's env_prefixes, so no provider, repository value or run may
// carry it: it could hold or redirect the host's credential. No exception (a harness's PREFIX_API_KEY is not one).
// runner/src/config.ts repoHostEnvReserved is the same rule.
func RepoHostEnvReserved(name string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

func CheckConfig(name string, data []byte) (any, []string) {
	doc, err := ParseDoc(data)
	if err != nil {
		return nil, []string{name + ": invalid JSON"}
	}
	problems := Validate(doc)
	if len(problems) == 0 {
		return doc, nil
	}
	lines := []string{fmt.Sprintf("%s: schema %d validation failed", name, ConfigSchemaVersion)}
	for _, p := range problems {
		if p.Path == "" {
			lines = append(lines, "  "+p.Message)
		} else {
			lines = append(lines, "  "+p.Path+": "+p.Message)
		}
	}
	return doc, lines
}

func Validate(doc any) []Problem {
	root, ok := doc.(*Object)
	if !ok {
		return []Problem{{"", "config root must be an object"}}
	}
	v := &validation{}
	v.unknownKeys(root)
	v.root(root)
	v.mentions(root)
	v.boxPeople(root)
	v.backup(root)
	v.harness(root)
	v.repos(root)
	v.projects(root)
	v.bindings(root)
	v.providers(root)
	v.models(root)
	v.limits(root)
	v.extensions(root)
	return v.problems
}

type validation struct{ problems []Problem }

func (v *validation) add(path, message string) {
	v.problems = append(v.problems, Problem{path, message})
}

func field(v any, key string) any {
	if o, ok := v.(*Object); ok {
		x, _ := o.Get(key)
		return x
	}
	return nil
}

// present is the runner's reading of an optional key: its value when there (null and false included), else def.
func present(v any, key string, def any) any {
	if has(v, key) {
		return field(v, key)
	}
	return def
}

func has(v any, key string) bool {
	if o, ok := v.(*Object); ok {
		_, found := o.Get(key)
		return found
	}
	return false
}

func alt(a, b any) any {
	if a == nil || a == false {
		return b
	}
	return a
}

func orDefault(v, def any) any {
	if v == nil {
		return def
	}
	return v
}

func isObject(v any) bool { _, ok := v.(*Object); return ok }
func isArray(v any) bool  { _, ok := v.([]any); return ok }

func isString(v any) bool { _, ok := v.(string); return ok }

func nonEmptyString(v any) bool { s, ok := v.(string); return ok && s != "" }

func number(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case json.Number:
		x, err := strconv.ParseFloat(n.String(), 64)
		if err != nil {
			return 0, false
		}
		f = x
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	case float64:
		f = n
	default:
		return 0, false
	}
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

func whole(f float64) bool { return math.Floor(f) == f }

type entry struct {
	key   string
	value any
}

func entries(v any) ([]entry, bool) {
	switch x := v.(type) {
	case *Object:
		out := make([]entry, 0, len(x.keys))
		for _, k := range x.keys {
			out = append(out, entry{k, x.values[k]})
		}
		return out, true
	case []any:
		out := make([]entry, 0, len(x))
		for i, e := range x {
			out = append(out, entry{strconv.Itoa(i), e})
		}
		return out, true
	case nil:
		return nil, true
	}
	return nil, false
}

func (v *validation) unknownKeys(doc any) {
	var walk func(x any, path []any)
	walk = func(x any, path []any) {
		switch o := x.(type) {
		case *Object:
			if allowed := keysAt(path); allowed != nil {
				keys := o.Keys()
				sort.Strings(keys)
				for _, k := range keys {
					if !slices.Contains(allowed, k) {
						v.add(dotted(append(append([]any(nil), path...), k)), "unknown key")
					}
				}
			}
			for _, k := range o.keys {
				walk(o.values[k], append(append([]any(nil), path...), k))
			}
		case []any:
			for i, e := range o {
				walk(e, append(append([]any(nil), path...), i))
			}
		}
	}
	walk(doc, nil)
}

func dotted(path []any) string {
	parts := make([]string, len(path))
	for i, p := range path {
		switch x := p.(type) {
		case string:
			parts[i] = x
		case int:
			parts[i] = strconv.Itoa(x)
		}
	}
	return strings.Join(parts, ".")
}

func (v *validation) root(c *Object) {
	if f, ok := number(alt(field(c, "schema_version"), nil)); !ok || f != ConfigSchemaVersion {
		v.add("schema_version", "must be 4")
	}
	if !nonEmptyString(field(c, "admin_user")) {
		v.add("admin_user", "must be a non-empty string")
	}
	if !isArray(field(c, "repos")) {
		v.add("repos", "must be an array (it may be empty)")
	}
	if !isObject(field(c, "limits")) {
		v.add("limits", "must be an object")
	}
}

// mentions is optional; an absent or null prefix means /abox; a present key is checked, null and false included.
func (v *validation) mentions(c *Object) {
	if !has(c, "mentions") {
		return
	}
	m, ok := field(c, "mentions").(*Object)
	if !ok {
		v.add("mentions", "must be an object")
		return
	}
	prefix, ok := orDefault(field(m, "prefix"), "/abox").(string)
	if !ok || !mentionPrefix.MatchString(prefix) {
		v.add("mentions.prefix", "must be a slash word such as /abox (lowercase letters, digits, - and _)")
	}
}

// backup is optional; scheduled, true when absent, turns the nightly backup (abox-backup.timer) on or off.
func (v *validation) backup(c *Object) {
	if !has(c, "backup") {
		return
	}
	b, ok := field(c, "backup").(*Object)
	if !ok {
		v.add("backup", "must be an object")
		return
	}
	if _, ok := orDefault(field(b, "scheduled"), true).(bool); !ok {
		v.add("backup.scheduled", "must be true or false")
	}
}

func (v *validation) repos(c *Object) {
	list, ok := entries(alt(field(c, "repos"), []any{}))
	if !ok {
		return
	}
	seen := map[string]string{} // slug, compared without case, to where it was listed
	for _, e := range list {
		p := "repos[" + e.key + "]"
		r, ok := e.value.(*Object)
		if !ok {
			v.add(p, "must be an object")
			continue
		}
		if slug, ok := field(r, "slug").(string); !ok || !ValidRepoSlug(slug) {
			v.add(p+".slug", "must look like owner/repo")
		} else if first, dup := seen[strings.ToLower(slug)]; dup {
			v.add(p+".slug", "repeats "+first+" (owner and repository names ignore case)")
		} else {
			seen[strings.ToLower(slug)] = p
		}
		if b, ok := field(r, "base").(string); !ok || !IsBranchName(b) {
			v.add(p+".base", "must be a branch name")
		}
		for _, key := range []string{"setup", "test"} {
			if !has(r, key) {
				continue
			}
			items, ok := field(r, key).([]any)
			bad := !ok
			for _, item := range items {
				if !isString(item) {
					bad = true
				}
			}
			if bad {
				v.add(p+"."+key, "must be an array of strings")
			}
		}
		if f, ok := number(present(r, "timeout_min", json.Number("60"))); !ok || f <= 0 {
			v.add(p+".timeout_min", "must be a positive number")
		}
		for _, key := range []string{"enabled", "new_thread_hint", "plan_first", "keep_plan"} {
			if _, ok := present(r, key, true).(bool); !ok {
				v.add(p+"."+key, "must be a boolean")
			}
		}
		if has(r, "max_parallel_runs") {
			if _, ok := RepoParallelRuns(field(r, "max_parallel_runs")); !ok {
				v.add(p+".max_parallel_runs", fmt.Sprintf("must be a whole number from 1 to %d", MaxRepoSlots))
			}
		}
		v.handoffTokens(r, p)
		v.planFolder(r, p)
		v.namedHarness(c, r, p)
	}
}

func (v *validation) objectOfObjects(x any, path, what string) {
	o, ok := x.(*Object)
	if !ok {
		v.add(path, "must be "+what)
		return
	}
	for _, k := range o.keys {
		if !extensionID.MatchString(k) {
			v.add(path+"."+k, "is not an extension id (lower-case letters, digits and -)")
		} else if !isObject(o.values[k]) {
			v.add(path+"."+k, "must be an object")
		}
	}
}

func (v *validation) extensions(c *Object) {
	if has(c, "extensions") {
		v.objectOfObjects(field(c, "extensions"), "extensions", "an object of extension ids (each one's options an object)")
	}
}

// modelRefOK: provider/model#variant, no space, no `#` in provider or model, the variant [A-Za-z0-9._-]+ (it reaches
// the repo host's comments in a code span, which a backtick ends).
func modelRefOK(v any) bool {
	return ModelRefOK(v)
}

// ModelRefOK: v is a model reference (modelRefOK's form), the format model-ref of an extension's option.
func ModelRefOK(v any) bool {
	s, ok := v.(string)
	return ok && modelRef.MatchString(s)
}

func modelRefRule(v any) string {
	if s, ok := v.(string); ok && strings.Contains(s, "#") {
		return "must be provider/model or provider/model#variant"
	}
	return "must be provider/model"
}

func (v *validation) provider(id string, value any) {
	base := "providers." + id
	p, ok := value.(*Object)
	if !ok {
		v.add(base, "must be an object")
		return
	}
	settings := alt(field(p, "settings"), NewObject())
	if !isObject(settings) {
		v.add(base+".settings", "must be an object")
	} else if url := alt(field(settings, "baseURL"), ""); url != "" && !isString(url) {
		v.add(base+".settings.baseURL", "must be a URL string")
	} else if problem := baseURLProblem(url, id); problem != "" {
		v.add(base+".settings.baseURL", problem)
	}
	if has(p, "env") {
		env := field(p, "env")
		names, isList := env.([]any)
		good := isList
		for _, n := range names {
			if s, ok := n.(string); !ok || !envName.MatchString(s) {
				good = false
			}
		}
		if good {
			for _, n := range names {
				if s := n.(string); providerEnvReserved(id, s) {
					v.add(base+".env", s+" is a reserved variable name")
				}
			}
		} else {
			v.add(base+".env", "must be an array of environment variable names (A-Z, 0-9, _)")
		}
	}
	models := alt(field(p, "models"), NewObject())
	if !isObject(models) {
		v.add(base+".models", "must be an object")
		return
	}
	me, _ := entries(models)
	for _, m := range me {
		v.model(base+".models."+m.key, m.value)
	}
}

func (v *validation) model(path string, value any) {
	model, ok := value.(*Object)
	if !ok {
		v.add(path, "must be an object")
		return
	}
	if !nonEmptyString(field(model, "modelID")) {
		v.add(path+".modelID", "must be a non-empty string")
	}
	switch limit := alt(field(model, "limit"), nil).(type) {
	case nil:
	case *Object:
		le, _ := entries(limit)
		for _, l := range le {
			if !slices.Contains([]string{"context", "input", "output"}, l.key) {
				v.add(path+".limit."+l.key, "unknown limit key")
			}
		}
		for _, l := range le {
			if f, ok := number(l.value); !ok || !whole(f) || f <= 0 {
				v.add(path+".limit."+l.key, "must be a positive integer")
			}
		}
	default:
		v.add(path+".limit", "must be an object")
	}
	nonNegative := func(x any) bool { f, ok := number(x); return ok && f >= 0 }
	switch cost := alt(field(model, "cost"), nil).(type) {
	case nil:
	case *Object:
		cp := path + ".cost"
		for _, side := range []string{"input", "output"} {
			if !nonNegative(alt(field(cost, side), nil)) {
				v.add(cp+"."+side, "must be a non-negative number (USD per 1M tokens)")
			}
		}
		switch cache := alt(field(cost, "cache"), nil).(type) {
		case nil:
		case *Object:
			ce, _ := entries(cache)
			for _, c := range ce {
				if !nonNegative(c.value) {
					v.add(cp+".cache."+c.key, "must be a non-negative number (USD per 1M tokens)")
				}
			}
		default:
			v.add(cp+".cache", "must be an object with read and/or write")
		}
	default:
		v.add(path+".cost", "must be an object with input and output (USD per 1M tokens)")
	}
}

func (v *validation) limits(c *Object) {
	l, ok := alt(field(c, "limits"), NewObject()).(*Object)
	if !ok {
		return
	}
	if f, ok := number(present(l, "max_fix_loops", json.Number("2"))); !ok || f < 0 || !whole(f) {
		v.add("limits.max_fix_loops", "must be a whole number >= 0 (0 disables the review limit)")
	}
	if f, ok := number(present(l, "max_cost_per_run_usd", json.Number("2"))); !ok || f < 0 {
		v.add("limits.max_cost_per_run_usd", "must be a number >= 0 (0 disables the limit)")
	}
	if f, ok := number(present(l, "max_cost_per_day_usd", json.Number("15"))); !ok || f < 0 {
		v.add("limits.max_cost_per_day_usd", "must be a number >= 0 (0 disables the limit)")
	}
	// optional, read with a default by the runner; checked by presence, so a recorded null or false is an error
	if has(l, "trail_retention_days") {
		if f, ok := number(field(l, "trail_retention_days")); !ok || f < 0 || !whole(f) {
			v.add("limits.trail_retention_days", "must be a whole number >= 0 (0 keeps trails forever)")
		}
	}
	if has(l, "trail_max_mb") {
		if f, ok := number(field(l, "trail_max_mb")); !ok || f < 0 {
			v.add("limits.trail_max_mb", "must be a number >= 0 (0 disables the size cap)")
		}
	}
	if has(l, "max_parallel_runs") {
		value := field(l, "max_parallel_runs")
		if _, ok := parallelRunsOverride(value); value == nil || !ok {
			v.add("limits.max_parallel_runs", fmt.Sprintf(`must be "auto" or a whole number from 1 to %d`, MaxSlots))
		}
	}
	if has(l, "max_builders_per_run") {
		if _, ok := BuildersPerRunValue(field(l, "max_builders_per_run")); !ok {
			v.add("limits.max_builders_per_run", fmt.Sprintf("must be a whole number from 1 to %d (1: one builder at a time)", MaxBuildersPerRun))
		}
	}
	v.stallLimits(l)
}

const MaxBuildersPerRun = 6

func BuildersPerRunValue(value any) (int, bool) { return wholeIn(value, MaxBuildersPerRun) }

const MaxRepoSlots = 4

func RepoParallelRuns(value any) (int, bool) { return wholeIn(value, MaxRepoSlots) }

// wholeIn: value as a whole number from 1 to max.
func wholeIn(value any, max float64) (int, bool) {
	f, ok := number(value)
	if !ok || !whole(f) || f < 1 || f > max {
		return 0, false
	}
	return int(f), true
}

func parallelRunsOverride(value any) (int, bool) {
	if value == nil {
		return 0, true
	}
	if text, ok := value.(string); ok {
		return 0, text == "auto"
	}
	return wholeIn(value, MaxSlots)
}

// IsBranchName: git's ref-name shape (git check-ref-format), held for a repository's base and the host's default.
func IsBranchName(b string) bool {
	if b == "" || len(b) > 255 || b == "@" || strings.HasPrefix(b, "-") || strings.HasSuffix(b, ".") ||
		strings.Contains(b, "..") || strings.Contains(b, "@{") || strings.ContainsAny(b, " ~^:?*[\\\x7f") {
		return false
	}
	for _, r := range b {
		if r < 0x20 {
			return false
		}
	}
	for _, c := range strings.Split(b, "/") {
		if c == "" || strings.HasPrefix(c, ".") || strings.HasSuffix(c, ".lock") {
			return false
		}
	}
	return true
}

// ConfigFault says in one line why file is not valid, from CheckConfig's lines: the first problem, and how many more.
func ConfigFault(file string, problems []string) string {
	fault := fmt.Sprintf("%s fails schema %d validation", file, ConfigSchemaVersion)
	if len(problems) == 0 {
		return fault
	}
	if len(problems) > 1 {
		problems = problems[1:] // a heading
	}
	fault += ": " + strings.TrimPrefix(strings.TrimSpace(problems[0]), file+": ")
	if more := len(problems) - 1; more > 0 {
		fault += fmt.Sprintf(" (and %d more)", more)
	}
	return fault
}
