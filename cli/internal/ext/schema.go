package ext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// The manifest's JSON Schema, built by reflection over Manifest with schemaRules (Check's own patterns and enums) and
// schemaText. `abox ext validate` stays the judge.

const SchemaDraft = "https://json-schema.org/draft/2020-12/schema"

// The rules a schema can say that Check states otherwise; Check's tests hold them equal.
var (
	modePattern     = regexp.MustCompile(`^0[0-7][0-7][0145]$`)
	placedPattern   = regexp.MustCompile(`^(/etc/abox/ext/|/opt/abox/tools/|~/)`)
	dataDirPattern  = regexp.MustCompile(`^(/var/lib/|/var/backups/|~/)`)
	downloadPattern = regexp.MustCompile(`^https://`)
	rootDataPattern = regexp.MustCompile(`^(/var/lib/|/var/backups/)`)
	ownedPattern    = regexp.MustCompile(`^/var/(lib|backups)/[^/]+/[A-Za-z0-9._/-]+$`)
)

// privateDataPattern: systemd's StateDirectory= root, never a data folder.
var privateDataPattern = regexp.MustCompile(`^/var/lib/private(/|$)`)

var (
	optionTypes = []string{"string", "boolean", "number", "object"}
	generators  = []string{"hex32"}
)

type schemaRule struct {
	pattern   *regexp.Regexp
	notMatch  *regexp.Regexp // a pattern the value must not match (the schema's not)
	keys      *regexp.Regexp
	fixedKeys []string
	enum      []string
	minLength int
	minItems  int
	maxItems  int
	bounds    *[2]int
	oneOf     []string // an object's keys, exactly one of which it has
	orTrue    bool     // a string, or true
}

// schemaRules are keyed by path: `parent.key`, `list[]`, `map.NAME`, `option.`.
var schemaRules = map[string]schemaRule{
	"id":                                   {pattern: idPattern},
	"version":                              {pattern: versionPattern},
	"name":                                 {minLength: 1},
	"description":                          {minLength: 1},
	"icon":                                 {minLength: 1},
	"notice":                               {pattern: noticePattern},
	"requires[]":                           {pattern: idPattern},
	"options":                              {keys: optionPattern},
	"option.type":                          {enum: optionTypes},
	"option.description":                   {minLength: 1},
	"option.format":                        {enum: allFormatNames()},
	"option.properties":                    {keys: optionPattern},
	"packages.npm[].name":                  {pattern: npmNamePatternWithTarget},
	"packages.npm[].version":               {pattern: npmVersionPattern},
	"packages.npm[].integrity":             {keys: npmKeyPattern},
	"packages.npm[].integrity.NAME":        {pattern: npmIntegrityPattern},
	"packages.npm[].to":                    {pattern: npmToPattern},
	"packages.apt[]":                       {pattern: packagePattern},
	"packages.apt_repository.url":          {pattern: repoURLPattern},
	"packages.apt_repository.key":          {pattern: repoURLPattern},
	"packages.apt_repository.key_sha256":   {pattern: sha256Pattern},
	"packages.apt_repository.suite":        {pattern: repoSuitePattern},
	"packages.apt_repository.components":   {minItems: 1},
	"packages.apt_repository.components[]": {pattern: repoWordPattern},
	"packages.apt_repository.distros[]":    {pattern: distroIDPattern},
	"packages.conflicts[].package":         {pattern: packagePattern},
	"packages.conflicts[].why":             {minLength: 1},
	"packages.units[]":                     {pattern: packagedUnitPattern},
	"files[].url":                          {fixedKeys: Arches},
	"files[].url.NAME":                     {pattern: downloadPattern},
	"files[].sha256":                       {fixedKeys: Arches},
	"files[].sha256.NAME":                  {pattern: sha256Pattern},
	"files[].target":                       {pattern: placedPattern},
	"files[].mode":                         {pattern: modePattern},
	"credentials":                          {keys: credPattern},
	"credentials.NAME":                     {oneOf: []string{"generate", "supplied"}},
	"credentials.NAME.generate":            {enum: generators},
	"credentials.NAME.unless_data":         {pattern: rootDataPattern},
	"models":                               {keys: modelNamePattern},
	"models.NAME.option":                   {pattern: optionPattern},
	"models.NAME.apis":                     {minItems: 1},
	"models.NAME.apis[]":                   {pattern: apiPattern},
	"services.NAME.models[]":               {pattern: modelNamePattern},
	"capabilities.docker.images":           {keys: imageNamePattern},
	"capabilities.docker.images.NAME":      {pattern: imageRefPattern},
	"resources.disk_gib":                   {bounds: &[2]int{0, NeedsMax}},
	"resources.mem_gib":                    {bounds: &[2]int{0, NeedsMax}},
	"services":                             {keys: servicePattern},
	"services.NAME.run":                    {minItems: 1, maxItems: CommandWordsMax},
	"services.NAME.stop":                   {minItems: 1, maxItems: CommandWordsMax},
	"services.NAME.type":                   {enum: ServiceTypes},
	"services.NAME.as":                     {enum: ServiceAccounts},
	"services.NAME.restart":                {enum: ServiceRestarts},
	"services.NAME.env":                    {keys: envPattern},
	"services.NAME.credentials[]":          {pattern: credPattern},
	"services.NAME.timeout":                {bounds: &[2]int{0, ServiceTimeoutMax}},
	"provides":                             {keys: contractNamePattern},
	"provides.NAME.service":                {pattern: servicePattern},
	"provides.NAME.url":                    {pattern: provideURLPattern},
	"provides.NAME.revision":               {bounds: &[2]int{1, RevisionMax}},
	"consumes":                             {keys: contractNamePattern},
	"consumes.NAME.service":                {pattern: servicePattern},
	"checks[].command":                     {minItems: 1, maxItems: CommandWordsMax},
	"checks[].timeout":                     {bounds: &[2]int{0, ProbeTimeoutMax}},
	"checks[].name":                        {pattern: checkNamePattern},
	"checks[].reads":                       {maxItems: ProbeReadsMax},
	"checks[].reads[]":                     {pattern: checkReadsPattern},
	"data.dirs[]":                          {pattern: dataDirPattern, notMatch: privateDataPattern},
	"data.owners":                          {keys: ownedPattern},
	"data.owners.NAME":                     {bounds: &[2]int{OwnerUIDMin, OwnerUIDMax}},
	"data.backup":                          {orTrue: true},
	"data.restore":                         {orTrue: true},
	"agents.path[]":                        {pattern: placedPattern},
	"agents.env":                           {keys: envPattern},
	"agents.dirs[]":                        {minLength: 1},
	"repo.prepare[]":                       {minLength: 1},
	"web.ops[]":                            {pattern: opNamePattern},
	"ops":                                  {keys: opPattern},
	"ops.NAME.run":                         {minItems: 1, maxItems: CommandWordsMax},
	"ops.NAME.summary":                     {minLength: 1},
	"ops.NAME.timeout_s":                   {bounds: &[2]int{1, OpTimeoutMax}},
	"ops.NAME.args":                        {keys: opPattern},
	"ops.NAME.args.NAME.type":              {enum: OpArgTypes},
	"ops.NAME.args.NAME.description":       {minLength: 1},
	"ops.NAME.args.NAME.max_len":           {bounds: &[2]int{1, OpArgMaxLen}},
	"ops.NAME.credentials[]":               {pattern: credPattern},
	"ops.NAME.seals[]":                     {pattern: credPattern},
	"ops.NAME.sets[]":                      {pattern: optionPattern},
	"ops.NAME.handoff.callback":            {pattern: opPattern},
	"ops.NAME.handoff.origins":             {minItems: 1, maxItems: OpOriginsMax},
	"ops.NAME.handoff.origins[]":           {pattern: downloadPattern},
}

func init() {
	maps.Copy(schemaText, map[string]string{
		"ops": "The extension's admin operations, by name (lowercase letters, digits and _, a letter first, 32 at most; " +
			"16 at most): an admin asks one as <id>.NAME from the CLI (abox ext op), the web, or this extension's page. " +
			"Each runs as the extension (its own account and sandbox, as its services), with only the credentials it " +
			"lists, and answers one JSON object on stdout (1 MiB at most): result, and the effects abox checks against " +
			"seals and sets before it applies them (seal, set), or a browser form (handoff). Shown at consent; a change " +
			"is a changed consent.",
		"ops.NAME":           "One operation.",
		"ops.NAME.summary":   "One line on what it does (120 characters at most), shown at consent and by abox ext ops.",
		"ops.NAME.run":       "Its command, a service's rules: {{node}}, {{ext.dir}}/FILE or a plain absolute path outside abox's tree first; no $, no shell. Its request comes on stdin: {op, args, options, box}. Without it the op runs the entry's export ops.NAME (main.ts at the folder's root) through abox's runner, which speaks this protocol.",
		"ops.NAME.write":     "It changes something: the web asks it with a write's rules, and every call is audited.",
		"ops.NAME.sensitive": "It reaches a credential: the web asks it of a fresh login only, and its answer is never kept.",
		"ops.NAME.args":      "Its arguments, by name, decoded strictly before it runs (an unknown one, a wrong type: refused).",
		"ops.NAME.args.NAME": "One argument.",
		"ops.NAME.args.NAME.type": "string, number, boolean or secret: a secret reaches the op on stdin only, never its argv, " +
			"the audit or a log; the CLI takes it from a file or stdin only (--secret KEY=PATH|-).",
		"ops.NAME.args.NAME.description": "What the argument is.",
		"ops.NAME.args.NAME.enum":        "A string's values.",
		"ops.NAME.args.NAME.pattern":     "A regular expression a string must match.",
		"ops.NAME.args.NAME.max_len":     "A string's length at most (bytes; 4096 when absent).",
		"ops.NAME.credentials":           "The extension's credentials its unit loads ($CREDENTIALS_DIRECTORY/NAME), none else.",
		"ops.NAME.network":               "It reaches the network (as a service's network: never the box's loopback, nor the local network).",
		"ops.NAME.timeout_s":             "Its bound in seconds (1-900, 60 when absent): stopped at it, nothing of it applied.",
		"ops.NAME.seals":                 "The extension's supplied credentials its answer may seal (seal: {NAME: VALUE}).",
		"ops.NAME.sets":                  "The extension's options its answer may set (set: {KEY: VALUE}), each checked by its option's rules.",
		"ops.NAME.handoff": "It answers a browser form (handoff: {action, fields, keep}) the web sends the admin's browser " +
			"to; abox adds the state and keeps keep (4 KiB at most) beside it.",
		"ops.NAME.handoff.callback": "The extension's op (callback: true) that finishes it: it gets {code, kept}.",
		"ops.NAME.handoff.origins":  "The https origins the form may go to (no wildcard, 4 at most), shown at consent.",
		"ops.NAME.callback": "It is asked only by the web's hand-off route, never by the CLI, a page or the web's " +
			"operations: an op's handoff names it.",
	})
}

func Schema(version string) []byte {
	g := &schemaGen{}
	root := g.object(reflect.TypeOf(Manifest{}), "")
	head := orderedObject{
		{"$schema", SchemaDraft},
		{"$id", "urn:abox:extension:" + version},
		{"title", "abox extension manifest (extension.json)"},
		{"description", "The manifest of an abox extension, for abox " + version + ". `abox ext validate DIR` is the " +
			"judge: it also checks what a schema cannot (the names that must start with the id, the files the manifest " +
			"names, abox's own names, the data hooks and Compose files as text)."},
		{"x-abox-version", version},
	}
	doc := append(head, root...)
	doc = append(doc, kv{"$defs", orderedObject{{"option", g.object(reflect.TypeOf(Option{}), "option")}}})
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func schemaWalk() *schemaGen {
	g := &schemaGen{used: map[string]bool{}}
	g.object(reflect.TypeOf(Manifest{}), "")
	g.object(reflect.TypeOf(Option{}), "option")
	sort.Strings(g.walked)
	sort.Strings(g.missing)
	return g
}

func allFormatNames() []string {
	var out []string
	for name := range Formats {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

type schemaGen struct {
	walked   []string
	missing  []string
	used     map[string]bool
	order    []string
	types    map[string]reflect.Type
	required map[string]bool
}

var (
	optionType = reflect.TypeOf(Option{})
	// rawType: a value of any JSON type (a file's content)
	rawType = reflect.TypeOf(json.RawMessage(nil))
)

func (g *schemaGen) object(t reflect.Type, at string) orderedObject {
	props := orderedObject{}
	var required []any
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || name == "" {
			continue
		}
		p := join(at, name)
		props = append(props, kv{name, g.value(f.Type, p, true)})
		if f.Tag.Get("schema") == "required" {
			required = append(required, name)
			if g.required == nil {
				g.required = map[string]bool{}
			}
			g.required[p] = true
		}
	}
	out := orderedObject{{"type", "object"}}
	if at != "" {
		out = append(out, kv{"description", g.text(at)})
	}
	out = append(out, kv{"properties", props})
	if len(required) > 0 {
		out = append(out, kv{"required", required})
	}
	if keys := schemaRules[at].oneOf; len(keys) > 0 {
		var one []any
		for _, k := range keys {
			// ajv's strict mode wants a required key defined beside it
			one = append(one, orderedObject{{"properties", orderedObject{{k, true}}}, {"required", []any{k}}})
		}
		out = append(out, kv{"oneOf", one})
	}
	return append(out, kv{"additionalProperties", false})
}

func (g *schemaGen) value(t reflect.Type, at string, described bool) orderedObject {
	g.walked = append(g.walked, at)
	g.order = append(g.order, at)
	if g.types == nil {
		g.types = map[string]reflect.Type{}
	}
	g.types[at] = t
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	r := schemaRules[at]
	if t == optionType {
		out := orderedObject{{"$ref", "#/$defs/option"}}
		if described {
			out = append(out, kv{"description", g.text(at)})
		}
		return out
	}
	if t.Kind() == reflect.Struct {
		return g.object(t, at)
	}
	var out orderedObject
	switch {
	case t == rawType:
		out = orderedObject{}
	case r.orTrue:
		out = orderedObject{{"anyOf", []any{orderedObject{{"type", "string"}}, orderedObject{{"const", true}}}}}
	case t.Kind() == reflect.String:
		out = orderedObject{{"type", "string"}}
	case t.Kind() == reflect.Bool:
		out = orderedObject{{"type", "boolean"}}
	case t.Kind() == reflect.Int:
		out = orderedObject{{"type", "integer"}}
	case t.Kind() == reflect.Interface:
		out = orderedObject{}
	case t.Kind() == reflect.Slice:
		out = orderedObject{{"type", "array"}}
	case t.Kind() == reflect.Map:
		out = orderedObject{{"type", "object"}}
	default:
		panic(fmt.Sprintf("ext.Schema: %s at %s has no JSON Schema form", t, at))
	}
	if described {
		out = append(out, kv{"description", g.text(at)})
	}
	switch {
	case r.pattern != nil:
		out = append(out, kv{"pattern", r.pattern.String()})
	case len(r.enum) > 0:
		out = append(out, kv{"enum", anyList(r.enum)})
	}
	if r.notMatch != nil {
		out = append(out, kv{"not", orderedObject{{"pattern", r.notMatch.String()}}})
	}
	if r.minLength > 0 {
		out = append(out, kv{"minLength", r.minLength})
	}
	if r.bounds != nil {
		out = append(out, kv{"minimum", r.bounds[0]}, kv{"maximum", r.bounds[1]})
	}
	switch {
	case t == rawType:
	case t.Kind() == reflect.Slice:
		item := t.Elem()
		out = append(out, kv{"items", g.value(item, at+"[]", isStruct(item))})
		if r.minItems > 0 {
			out = append(out, kv{"minItems", r.minItems})
		}
		if r.maxItems > 0 {
			out = append(out, kv{"maxItems", r.maxItems})
		}
	case t.Kind() == reflect.Map:
		elem := t.Elem()
		v := g.value(elem, at+".NAME", isStruct(elem) && elem != optionType)
		switch {
		case len(r.fixedKeys) > 0:
			props := orderedObject{}
			for _, k := range r.fixedKeys {
				props = append(props, kv{k, v})
			}
			out = append(out, kv{"properties", props}, kv{"required", anyList(r.fixedKeys)})
		case r.keys != nil:
			out = append(out, kv{"patternProperties", orderedObject{{r.keys.String(), v}}})
		default:
			panic("ext.Schema: the map at " + at + " has no key rule")
		}
		out = append(out, kv{"additionalProperties", false})
	}
	return out
}

func (g *schemaGen) text(at string) string {
	if g.used == nil {
		g.used = map[string]bool{}
	}
	g.used[at] = true
	s, ok := schemaText[at]
	if !ok {
		g.missing = append(g.missing, at)
	}
	return s
}

func isStruct(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

func join(at, name string) string {
	if at == "" {
		return name
	}
	return at + "." + name
}

func anyList(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

type orderedObject []kv

type kv struct {
	k string
	v any
}

// MarshalJSON writes the keys in order; strings are not HTML-escaped (descriptions hold <id>).
func (o orderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	buf.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := enc.Encode(e.k); err != nil {
			return nil, err
		}
		buf.Truncate(buf.Len() - 1)
		buf.WriteByte(':')
		if err := enc.Encode(e.v); err != nil {
			return nil, err
		}
		buf.Truncate(buf.Len() - 1)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}
