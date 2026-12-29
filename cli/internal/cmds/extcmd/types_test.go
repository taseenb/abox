package extcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func typesRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	// no Node here, as validateRun: --for validates the folder as ext validate does
	h.Runner.On("node").Fails(fmt.Errorf("%w: node", sys.ErrNotFound))
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, append([]string{"ext", "types"}, args...)...)
	return code, h.Out.String(), h.Err.String()
}

func TestTypesPrintsAndWritesTheEntrysTypes(t *testing.T) {
	t.Parallel()
	code, out, errOut := typesRun(t)
	if code != 0 || errOut != "" || out != string(ext.EntryTypes()) || !strings.Contains(out, `declare module "abox:ext"`) {
		t.Fatalf("exit %d, stderr %q, %d bytes", code, errOut, len(out))
	}
	file := filepath.Join(t.TempDir(), ext.EntryTypesFile)
	if code, out, _ = typesRun(t, "--out", file); code != 0 || !strings.Contains(out, "to "+file+".") {
		t.Fatalf("--out: exit %d, %q", code, out)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != string(ext.EntryTypes()) {
		t.Fatalf("the file: %v", err)
	}
	if code, _, errOut = typesRun(t, "extra"); code != 2 || !strings.Contains(errOut, "ext types takes no argument") {
		t.Fatalf("an argument: exit %d, %q", code, errOut)
	}
}

// Every kind of option and argument the generator meets (the schema allows fewer: integer, a list and an unknown type
// still type), each op and service with or without a command. testdata/golden/types-for.d.ts holds what EntryTypesFor
// adds to EntryTypes; runner/test/init-templates.test.ts typechecks it with the fixed module and proves its types.
func TestTypesForTypesEveryOptionAndArgument(t *testing.T) {
	t.Parallel()
	m := &ext.Manifest{ID: "kinds", Options: map[string]ext.Option{
		"greeting": {Type: "string", Default: "hi", Description: "The greeting (set: it has a default)."},
		"name":     {Type: "string", Description: "Who, when given."},
		"port":     {Type: "number", Default: 8080.0, Description: "A port."},
		"retries":  {Type: "integer", Description: "How many times."},
		"verbose":  {Type: "boolean", Description: "Say more."},
		"level":    {Type: "string", Enum: []any{"low", "high"}, Default: "low", Description: "An enum of strings."},
		"size":     {Type: "number", Enum: []any{1.0, 2.5}, Description: "An enum of numbers."},
		"tags":     {Type: "array", Description: "A list."},
		"db": {Type: "object", Description: "Given whole or not at all.", Required: []string{"host"}, Properties: map[string]ext.Option{
			"host": {Type: "string", Description: "Required when db is given."},
			"port": {Type: "number", Description: "Optional."},
		}},
		"pool": {Type: "object", Description: "Always set: size has a default.", Required: []string{"name"}, Properties: map[string]ext.Option{
			"name": {Type: "string", Description: "Required when given, absent when only the default is set."},
			"size": {Type: "number", Default: 4.0, Description: "*/ ends no comment."},
		}},
		"odd-key": {Type: "mystery", Description: "An unknown type."},
	}, Ops: map[string]ext.AdminOp{
		"hello": {Summary: "Say hello", Args: map[string]ext.OpArg{"name": {Type: "string", Description: "Who to greet."}}},
		"deploy_app": {Summary: "Deploy", Args: map[string]ext.OpArg{
			"token": {Type: "secret", Description: "A secret is a string."},
			"env":   {Type: "string", Enum: []string{"dev", "prod"}, Description: "An enum argument."},
			"count": {Type: "number", Description: "A number."},
			"dry":   {Type: "boolean", Description: "A boolean."},
		}},
		"status": {Summary: "No arguments"},
		"shell":  {Summary: "A command: not the entry's", Run: []string{"/bin/true"}, Args: map[string]ext.OpArg{"x": {Type: "string"}}},
	}, Services: map[string]ext.Service{"beat": {}, "daemon": {Run: []string{"/bin/true"}}},
		Checks: []ext.Probe{{Name: "ready"}, {Command: []string{"/bin/true"}}}}
	got, err := ext.EntryTypesFor(m)
	if err != nil {
		t.Fatal(err)
	}
	fixed := string(ext.EntryTypes())
	if !strings.HasPrefix(string(got), fixed) {
		t.Fatal("EntryTypesFor does not start with EntryTypes")
	}
	clitest.Golden(t, "types-for.d.ts", strings.TrimPrefix(string(got), fixed))

	// two ops that give one type name: refused, naming both and the fix
	m = &ext.Manifest{ID: "twins", Ops: map[string]ext.AdminOp{"a_1": {Summary: "x"}, "a1": {Summary: "y"}}}
	if _, err := ext.EntryTypesFor(m); err == nil || !strings.Contains(err.Error(), "ops a1 and a_1 both name their arguments' type A1Args. Rename one in extension.json") {
		t.Fatalf("a colliding name: %v", err)
	}
}

// --for DIR: the folder's own types, as ext init --typecheck writes them; a folder that does not validate is refused
// with validate's problems.
func TestTypesForAFolder(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "hello")
	if code, _, errOut := initRun(t, parent, dir, "--service", "--typecheck"); code != 0 {
		t.Fatalf("ext init: exit %d, %q", code, errOut)
	}
	written, err := os.ReadFile(filepath.Join(dir, ext.EntryTypesFile))
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := typesRun(t, "--for", dir)
	if code != 0 || errOut != "" || out != string(written) {
		t.Fatalf("--for: exit %d, stderr %q, out %.300q", code, errOut, out)
	}
	for _, want := range []string{"export interface HelloArgs {", "hello: Op<HelloArgs, Options>;", "heartbeat: Service<Options>;", "heartbeat: Check<Options>;"} {
		if !strings.Contains(out, want) {
			t.Errorf("--for: no %q", want)
		}
	}
	file := filepath.Join(dir, "types.d.ts")
	if code, out, _ = typesRun(t, "--for", dir, "--out", file); code != 0 || !strings.Contains(out, "import type { Ops, Options } from") {
		t.Fatalf("--for --out: exit %d, %q", code, out)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != string(written) {
		t.Fatalf("the file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ext.ManifestFile), []byte(`{"id": "hello"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut = typesRun(t, "--for", dir); code == 0 || strings.Contains(out, "declare module") || !strings.Contains(out+errOut, "version") {
		t.Fatalf("a folder that does not validate: exit %d, %q, %q", code, out, errOut)
	}
}
