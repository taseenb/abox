package cli

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/flow"
)

// A box verb's box: `--box NAME`/`-b NAME`, else ABOX_BOX in the environment, else in ./.env, else the registry's
// default. No bare box name: a later command could take it, and a typo would read as an unknown command.
const (
	dotEnvFile    = ".env"
	dotEnvMax     = 64 << 10
	sourceEnviron = "ABOX_BOX in the environment"
	sourceDotEnv  = "ABOX_BOX in ./.env"
	sourceDefault = "the default box"
)

// .env counts only as a plain file of at most 64 KiB here, and only ABOX_BOX is read: its secrets are never touched.
func (e *Env) boxDefault() (name, source string) {
	if name, source = e.boxFromABOXBOX(); name != "" {
		return name, source
	}
	if e.DefaultBox != nil {
		if v, err := e.DefaultBox(); err == nil && v != "" {
			return v, sourceDefault
		}
	}
	return "", ""
}

func (e *Env) boxFromABOXBOX() (name, source string) {
	if v := e.Getenv("ABOX_BOX"); v != "" {
		return v, sourceEnviron
	}
	if e.FS == nil {
		return "", ""
	}
	info, err := e.FS.Stat(dotEnvFile)
	if err != nil || !info.Mode().IsRegular() || info.Size() > dotEnvMax {
		return "", ""
	}
	data, err := e.FS.ReadFile(dotEnvFile)
	if err != nil || len(data) > dotEnvMax {
		return "", ""
	}
	if v := parseDotEnvBox(data); v != "" {
		return v, sourceDotEnv
	}
	return "", ""
}

// parseDotEnvBox: the last ABOX_BOX line's value (`export`, quotes, trailing comment allowed).
func parseDotEnvBox(data []byte) string {
	box := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "ABOX_BOX" {
			continue
		}
		box = unquoteDotEnv(strings.TrimSpace(value))
	}
	return box
}

func unquoteDotEnv(v string) string {
	if v == "" {
		return ""
	}
	if q := v[0]; q == '"' || q == '\'' {
		end := strings.IndexByte(v[1:], q)
		if end < 0 {
			return ""
		}
		return v[1 : 1+end]
	}
	for i := 1; i < len(v); i++ {
		if v[i] == '#' && (v[i-1] == ' ' || v[i-1] == '\t') {
			v = v[:i]
			break
		}
	}
	return strings.TrimSpace(v)
}

func (e *Env) checkBox(name, source string) error {
	if e.KnownBox == nil {
		return flow.Usagef("unknown box %q. No boxes are registered. Run abox add NAME user@host to add one", name)
	}
	known, err := e.KnownBox(name)
	if err != nil {
		return err
	}
	if known {
		return nil
	}
	from := ""
	if source != "" {
		from = ", named by " + source
	}
	hint := "abox list shows the registered boxes"
	if e.BoxNames != nil {
		names, err := e.BoxNames()
		switch {
		case err != nil:
			return err
		case len(names) == 0:
			hint = "No boxes are registered. Register one with abox add NAME user@host"
		default:
			hint = "The registered boxes are " + strings.Join(names, ", ")
		}
	}
	return flow.Usagef("unknown box %q%s. %s", name, from, hint)
}

func bareBoxHint(word string) error {
	return flow.Usagef("unknown command: %s. %q is a registered box, so run abox -b %s VERB", word, word, word)
}
