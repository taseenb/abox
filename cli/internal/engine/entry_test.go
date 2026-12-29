package engine

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (w *extWorld) exportsAre(answer string) *[]sys.Cmd {
	calls := &[]sys.Cmd{}
	w.run.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "systemd-run" && slices.ContainsFunc(c.Args, func(a string) bool { return strings.Contains(a, "abox-exports-") })
	}).Responds(func(c sys.Cmd) sys.Result {
		*calls = append(*calls, c)
		mark, _ := io.ReadAll(c.Stdin)
		return sys.Result{Stdout: []byte(strings.TrimSpace(string(mark)) + " " + answer + "\n")}
	})
	return calls
}

// Before anything is applied the entry is imported as the extension, sandboxed, under Node's permission model; a
// missing export refuses the add, named, leaving nothing behind.
func TestAnEntryLackingAnExportRefusesTheAdd(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	calls := w.exportsAre(`{"exports": {"op": [], "service": ["hi"], "check": [], "backup": [], "restore": []}}`)
	w.sandboxed(&code)
	tree := w.addOutside("hi", map[string][]byte{
		ext.ManifestFile: []byte(`{"id": "hi", "version": "1.0.0", "name": "Hi", "description": "An entry.",
  "ops": {"hello": {"summary": "Say hello"}}, "services": {"hi": {}}}`),
		"main.ts": []byte("export const services = { hi: async () => {} };\n"),
	})
	err := w.e.Apply(w.desired(`{"extensions": {"hi": {}}}`))
	if err == nil || reason(err) != `extension hi: the extension was refused and nothing was applied: main.ts exports no op "hello"` {
		t.Fatalf("apply: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("imports: %d", len(*calls))
	}
	args := strings.Join((*calls)[0].Args, " ")
	for _, want := range []string{"--property=User=hi", "--permission --allow-fs-read=" + tree, filepath.Join(tree, "main.ts")} {
		if !strings.Contains(args, want) {
			t.Errorf("the import lacks %q: %s", want, args)
		}
	}
	if _, err := os.Stat(filepath.Join(w.p.Systemd, "abox-hi.service")); err == nil {
		t.Error("a unit was written")
	}
	if st, _ := w.e.State(); len(st) != 0 {
		t.Errorf("recorded: %v", st)
	}
}

// A declaration without command runs the entry's export through abox's runner (argv in the op's and service's units).
func TestAnEntrysOpAndServiceRunTheRunner(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.exportsAre(`{"exports": {"op": ["hello"], "service": ["hi"], "check": [], "backup": [], "restore": []}}`)
	w.sandboxed(&code)
	tree := w.addOutside("hi", map[string][]byte{
		ext.ManifestFile: []byte(`{"id": "hi", "version": "1.0.0", "name": "Hi", "description": "An entry.",
  "ops": {"hello": {"summary": "Say hello"}}, "services": {"hi": {}}}`),
		"main.ts": []byte("export const ops = { hello: () => 'hi' };\nexport const services = { hi: async () => {} };\n"),
	})
	w.mustApply(w.desired(`{"extensions": {"hi": {}}}`))
	node, runner, entry := ext.NodeBin(w.p.Tree), ext.RunnerScript(w.p.Tree), filepath.Join(tree, "main.ts")

	want := "\nExecStart=" + node + ` "` + runner + `" "service" "hi" "` + entry + `"` + "\n"
	if got := w.read(filepath.Join(w.p.Systemd, "abox-hi.service")); !strings.Contains(got, want) || !strings.Contains(got, "\nDynamicUser=yes\n") {
		t.Errorf("the service has no %q:\n%s", want, got)
	}
	call, err := (&OpRunner{e: w.e}).Prepare("hi", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(call.Cmd.Args, " "); !strings.HasSuffix(got, node+" "+runner+" op hello "+entry) ||
		!strings.Contains(got, "--property=User=hi") {
		t.Errorf("the op's unit: %s", got)
	}
}
