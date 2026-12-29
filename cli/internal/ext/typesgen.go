package ext

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// tsMember: an interface member's indent in the module.
const tsMember = "    "

// EntryTypesFor: EntryTypes, then a second declaration of module "abox:ext" (the two merge) with m's own types, from
// its manifest (`abox ext types --for DIR`): Options from options.*, NAMEArgs for each op the entry exports (HelloArgs
// for hello), and the entry's Ops, Services and Checks by name, each typed with Options. Two ops whose names give one
// type name are refused.
func EntryTypesFor(m *Manifest) ([]byte, error) {
	exports := m.EntryExports()
	args := map[string]string{} // op -> its arguments' type
	by := map[string]string{}   // type -> op
	for _, op := range exports[KindOp] {
		name := tsPascal(op) + "Args"
		if other, ok := by[name]; ok {
			return nil, fmt.Errorf("extension %s: ops %s and %s both name their arguments' type %s. Rename one in %s", m.ID, other, op, name, ManifestFile)
		}
		by[name], args[op] = op, name
	}
	var b strings.Builder
	b.Write(EntryTypes())
	fmt.Fprintf(&b, "\n// Extension %s's own types, from its %s (abox ext types --for DIR): run it again after changing the manifest.\n", m.ID, ManifestFile)
	b.WriteString("declare module \"abox:ext\" {\n")
	b.WriteString("  /** The extension's options (ctx.options); one with a default is always set. */\n")
	b.WriteString("  export interface Options " + tsObject(m.Options, nil, false, "  ") + "\n")
	for _, op := range exports[KindOp] {
		fmt.Fprintf(&b, "\n  /** ops.%s's arguments, each optional. */\n  export interface %s {", op, args[op])
		names := sortedKeys(m.Ops[op].Args)
		for _, a := range names {
			arg := m.Ops[op].Args[a]
			b.WriteString("\n" + tsDoc(arg.Description, tsMember) + tsMember + tsKey(a) + "?: " + tsArg(arg) + ";")
		}
		if len(names) > 0 {
			b.WriteString("\n  ")
		}
		b.WriteString("}\n")
	}
	table := func(name, what, kind string, typ func(string) string) {
		if len(exports[kind]) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n  /** The entry's %s: %s's with no command. */\n  export interface %s {\n", what, ManifestFile, name)
		for _, n := range exports[kind] {
			b.WriteString(tsMember + tsKey(n) + ": " + typ(n) + ";\n")
		}
		b.WriteString("  }\n")
	}
	table("Ops", "ops", KindOp, func(op string) string { return "Op<" + args[op] + ", Options>" })
	table("Services", "services", KindService, func(string) string { return "Service<Options>" })
	table("Checks", "checks", KindCheck, func(string) string { return "Check<Options>" })
	b.WriteString("}\n")
	return []byte(b.String()), nil
}

// tsObject: an object type of options, one line a key (indented under indent); a key is optional unless always
// set: a default (Resolve fills it in), or required (an object's required key, when the object cannot appear without
// being given).
func tsObject(options map[string]Option, required []string, set bool, indent string) string {
	names := sortedKeys(options)
	if len(names) == 0 {
		return "{}"
	}
	var b strings.Builder
	b.WriteString("{")
	for _, name := range names {
		o := options[name]
		optional := "?"
		if alwaysSet(o) || slices.Contains(required, name) && !set {
			optional = ""
		}
		fmt.Fprintf(&b, "\n%s%s  %s%s: %s;", tsDoc(o.Description, indent+"  "), indent, tsKey(name), optional, tsOption(o, indent+"  "))
	}
	return b.String() + "\n" + indent + "}"
}

// alwaysSet: an option Resolve always sets: one with a default, or an object one of whose keys is always set.
func alwaysSet(o Option) bool {
	if o.Type != "object" {
		return o.Default != nil
	}
	for _, p := range o.Properties {
		if alwaysSet(p) {
			return true
		}
	}
	return false
}

func tsOption(o Option, indent string) string {
	if len(o.Enum) > 0 {
		return tsLiterals(o.Enum)
	}
	switch o.Type {
	case "string":
		return "string"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "array", "list":
		return "unknown[]"
	case "object":
		return tsObject(o.Properties, o.Required, alwaysSet(o), indent)
	}
	return "unknown"
}

func tsArg(a OpArg) string {
	if len(a.Enum) > 0 {
		return tsLiterals(a.Enum)
	}
	switch a.Type {
	case "string", "secret":
		return "string"
	case "number":
		return "number"
	case "boolean":
		return "boolean"
	}
	return "unknown"
}

// tsLiterals: a union of JSON values' TypeScript literals.
func tsLiterals[T any](values []T) string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		data, err := json.Marshal(v)
		if err != nil {
			return "unknown"
		}
		out = append(out, string(data))
	}
	return strings.Join(out, " | ")
}

var tsIdentifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// tsKey: a property's name, quoted unless it is an identifier.
func tsKey(name string) string {
	if tsIdentifier.MatchString(name) {
		return name
	}
	data, _ := json.Marshal(name)
	return string(data)
}

// tsDoc: a description as a doc comment line before a property, "" without one.
func tsDoc(text, indent string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	return indent + "/** " + strings.ReplaceAll(text, "*/", "*\\/") + " */\n"
}

// tsPascal: an op's name in PascalCase (say_hello: SayHello).
func tsPascal(name string) string {
	var b strings.Builder
	for _, w := range strings.Split(name, "_") {
		if w != "" {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
	}
	return b.String()
}
