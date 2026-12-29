package ext

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// The entry: main.ts, else main.js, at the folder's root. A declared op, service, check or data hook with no command
// runs the entry's export of its name through abox's runner (runner/src/extmain.ts). Only the argv is implied: unit,
// account and sandbox come from the declaration, so the runner has the declared command's privileges and no more.

// EntryFiles: the entry's names, in lookup order.
var EntryFiles = []string{"main.ts", "main.js"}

// The runner's kinds: what of the entry it calls.
const (
	KindOp      = "op"
	KindService = "service"
	KindCheck   = "check"
)

// RunnerScript is abox's runner of an entry's exports.
func RunnerScript(tree string) string { return filepath.Join(tree, "runner", "src", "extmain.ts") }

// runnerPlaceholder: the runner's path in an implied argv; never a manifest's (Check refuses it).
const runnerPlaceholder = "runner"

func (m *Manifest) applyEntry(r Reader) {
	var found []string
	for _, name := range EntryFiles {
		info, err := r.Lstat(filepath.Join(m.Dir, name))
		switch {
		case err != nil:
		case !info.Mode().IsRegular():
			m.entryProblems = append(m.entryProblems, name+" is not a regular file")
		default:
			found = append(found, name)
		}
	}
	switch len(found) {
	case 0:
	case 1:
		m.Entry = found[0]
	default:
		m.entryProblems = append(m.entryProblems, "main.ts and main.js are both in the folder's root. Keep one of them as the entry")
	}
}

// implied: a commandless declaration's words: the runner calls export kind NAME.
func (m *Manifest) implied(kind, name string) []string {
	return []string{"{{node}}", "{{" + runnerPlaceholder + "}}", kind, name, "{{ext.dir}}/" + m.Entry}
}

func noEntry(at, key string) string {
	return fmt.Sprintf("%s has no %s and the folder has no main.ts (the entry whose export it would run)", at, key)
}

// EntryExports: the export names m's commandless declarations need, by kind.
func (m *Manifest) EntryExports() map[string][]string {
	out := map[string][]string{}
	for _, name := range m.OpNames() {
		if m.Ops[name].Run == nil {
			out[KindOp] = append(out[KindOp], name)
		}
	}
	for _, name := range sortedKeys(m.Services) {
		if m.Services[name].Run == nil {
			out[KindService] = append(out[KindService], name)
		}
	}
	for _, c := range m.Checks {
		if c.Command == nil && c.Name != "" {
			out[KindCheck] = append(out[KindCheck], c.Name)
		}
	}
	for _, role := range []string{HookBackup, HookRestore} {
		if m.hook(role).Entry() {
			out[role] = append(out[role], role)
		}
	}
	return out
}

// Hook: a data hook: a file of the folder, or true for the entry's backup() or restore().
type Hook string

// hookEntry: a hook given as true (UnmarshalJSON refuses the string).
const hookEntry Hook = "\x00entry"

// Entry: the hook is the entry's export.
func (h Hook) Entry() bool { return h == hookEntry }

func (h *Hook) UnmarshalJSON(b []byte) error {
	if string(b) == "true" {
		*h = hookEntry
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil || Hook(s) == hookEntry {
		return errors.New("a data hook is a path in the extension's folder or true (the entry's export)")
	}
	*h = Hook(s)
	return nil
}

func (h Hook) MarshalJSON() ([]byte, error) {
	if h.Entry() {
		return []byte("true"), nil
	}
	return json.Marshal(string(h))
}

func (m *Manifest) hook(role string) Hook {
	switch d := m.Data; {
	case d != nil && role == HookBackup:
		return d.Backup
	case d != nil && role == HookRestore:
		return d.Restore
	}
	return ""
}

// HookCommand: m's hook role's command line, args after it.
func (m *Manifest) HookCommand(tree, role string, args ...string) []string {
	if m.hook(role).Entry() {
		return append([]string{NodeBin(tree), RunnerScript(tree), role, role, filepath.Join(m.Dir, m.Entry)}, args...)
	}
	return HookArgv(tree, m.Dir, string(m.hook(role)), args...)
}

// EntryTypesFile: what `abox ext types` names the entry's types.
const EntryTypesFile = "abox-ext.d.ts"

// EntryTypes: module "abox:ext"'s declarations, then the page kit's global abox (authoring/types/abox-kit.d.ts, held
// equal to web/kit/abox.d.ts by a test).
func EntryTypes() []byte {
	data, err := authoring.ReadFile("authoring/types/" + EntryTypesFile)
	if err != nil {
		panic(err) // the binary's own
	}
	kit, err := authoring.ReadFile("authoring/types/abox-kit.d.ts")
	if err != nil {
		panic(err)
	}
	return append(append(data, '\n'), kit...)
}

// InlineContent: a string as is, any other JSON value indented two spaces with a final newline.
func InlineContent(raw json.RawMessage) ([]byte, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return []byte(s), nil
	}
	var b bytes.Buffer
	if err := json.Indent(&b, raw, "", "  "); err != nil {
		return nil, err
	}
	return append(b.Bytes(), '\n'), nil
}

// FileData: f's text from content or source; a download has none.
func (m *Manifest) FileData(f File, read func(string) ([]byte, error)) ([]byte, error) {
	if f.Content != nil {
		return InlineContent(f.Content)
	}
	return read(filepath.Join(m.Dir, filepath.FromSlash(f.Source)))
}
