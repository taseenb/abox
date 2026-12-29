package ext

import (
	"fmt"
	"strings"
)

// A credential's set_by and when. SetBy names the extension's own op that tests and seals the credential: abox auth set
// refuses it, and every hint names the op's command. When gives the option values under which the extension uses the
// credential: otherwise it is shown as not used (OPTION VALUE), neutral, never missing.

func init() {
	schemaRules["credentials.NAME.set_by"] = schemaRule{pattern: opPattern}
	schemaRules["credentials.NAME.when"] = schemaRule{keys: optionPattern}
	schemaText["credentials.NAME.set_by"] = "The extension's own op that tests and seals the credential (a declared op): " +
		"sudo abox auth set NAME is refused for it, and abox names the op's command instead."
	schemaText["credentials.NAME.when"] = "The options' values under which the extension uses the credential " +
		"({\"auth\": \"token\"}: declared string options, each a value it allows). Otherwise abox shows it as not used " +
		"(OPTION VALUE), and neither it nor the doctor asks for it."
}

// SetupCommand: the abox command (without sudo abox) that connects m from scratch, read from its declaration: its
// word's setup verb (WORD VERB), else ext setup ID for a declared setup; "" when it has none.
func (m *Manifest) SetupCommand() string {
	if m == nil {
		return ""
	}
	if c := m.Commands; c != nil && m.Setup != nil {
		for _, v := range sortedKeys(c.Verbs) {
			if c.Verbs[v].Setup {
				return c.Word + " " + v
			}
		}
	}
	if m.Setup != nil {
		return "ext setup " + m.ID
	}
	return ""
}

// OpCommand: the abox command (without sudo abox) that runs m's op, read from its declaration: its word's verb that
// runs the op (WORD VERB), else ext op ID OP.
func (m *Manifest) OpCommand(op string) string {
	if c := m.Commands; c != nil {
		for _, v := range sortedKeys(c.Verbs) {
			if c.Verbs[v].Op == op {
				return c.Word + " " + v
			}
		}
	}
	return "ext op " + m.ID + " " + op
}

// SealCommand: the abox command (without sudo abox) that seals credential name: its set_by op's, else auth set NAME.
func (m *Manifest) SealCommand(name string) string {
	if c := m.Credentials[name]; c.SetBy != "" {
		return m.OpCommand(c.SetBy)
	}
	return "auth set " + name
}

// SetByRefusal: abox auth set's refusal for a credential its extension's op seals, nil for any other.
func (m *Manifest) SetByRefusal(name string) error {
	c, ok := m.Credentials[name]
	if !ok || c.SetBy == "" {
		return nil
	}
	return fmt.Errorf("%s is tested before it is sealed. Run sudo abox %s", name, m.OpCommand(c.SetBy))
}

// NotUsed: the options (OPTION VALUE, by ", ") that leave credential name unused under resolved (ConfiguredOptions),
// "" when the extension uses it.
func (m *Manifest) NotUsed(name string, resolved map[string]any) string {
	c := m.Credentials[name]
	var off []string
	for _, k := range sortedKeys(c.When) {
		v, set := resolved[k]
		switch {
		case !set:
			off = append(off, k+" not set")
		case fmt.Sprint(v) != c.When[k]:
			off = append(off, fmt.Sprintf("%s %v", k, v))
		}
	}
	return strings.Join(off, ", ")
}

// checkCredentialUse: set_by a declared op; when's keys declared string options, each value one the option allows.
func (m *Manifest) checkCredentialUse(p *problems, name string, c Credential) {
	at := "credentials." + name
	if c.SetBy != "" {
		if _, ok := m.Ops[c.SetBy]; !ok {
			p.add("%s.set_by %q is not one of the extension's ops", at, c.SetBy)
		}
	}
	for _, k := range sortedKeys(c.When) {
		o, ok := m.Options[k]
		switch {
		case !ok:
			p.add("%s.when: %q is not one of the extension's options", at, k)
		case o.Type != "string":
			p.add("%s.when: %q is not a string option", at, k)
		default:
			if err := checkValue(o, c.When[k]); err != nil {
				p.add("%s.when.%s: %v", at, k, err)
			}
		}
	}
}
