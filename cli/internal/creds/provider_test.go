package creds

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A test that had no model to test the key on is not a success: the key is sealed, or stays so, not tested.
func TestAKeyThatNoModelTestedIsSaidNotTested(t *testing.T) {
	w, h := signInWorld(t, clitest.ReleaseHarness("opencode"), "abox-opencode.service",
		`{"schema_version":4,"providers":{"acme":{"settings":{"baseURL":"https://acme.test/v1"}}}}`+"\n")
	key := w.store.File("provider_acme")
	for _, dir := range []string{filepath.Dir(key), w.p.StateDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(key, []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.Runner.OnCmd(func(c sys.Cmd) bool { return slices.Contains(c.Args, "llm") }).Prints(box.KeyInDoubt + "\n")
	said := &steps{}
	w.e.Progress = said
	w.RecordProbes()
	if ok, err := w.testProviders("acme"); err != nil || !ok {
		t.Fatalf("%v %v: %s", ok, err, h.Err.String())
	}
	if !slices.Equal(said.done, []string{"acme's key is sealed, not tested"}) {
		t.Errorf("said %q", said.done)
	}
	if want := "the test cannot tell whether the key is good: the provider lists its models without a key. Choose a model of acme, then run " +
		"sudo abox provider test acme"; !slices.Equal(said.warnings, warnings{want}) {
		t.Errorf("warned %q, want %q", said.warnings, want)
	}
	if r, ok := w.LastProbe("provider_acme"); !ok || r.OK != nil || r.Verdict != box.ProbeUntestable {
		t.Errorf("the record: %v %+v", ok, r)
	}
}

// steps keeps what each step ended with.
type steps struct {
	warnings
	done []string
}

func (s *steps) Start(string) func(bool, string) {
	return func(_ bool, words string) { s.done = append(s.done, words) }
}

type warnings []string

func (w *warnings) Start(string) func(bool, string) { return func(bool, string) {} }
func (w *warnings) Say(string)                      {}
func (w *warnings) Warn(words string)               { *w = append(*w, words) }

// The probe's note is a sentence with its full stop: the warning adds no second one.
func TestAKeyThatWorksWithAWarningSaysItInSentences(t *testing.T) {
	w, h := signInWorld(t, clitest.ReleaseHarness("opencode"), "abox-opencode.service",
		`{"schema_version":4,"providers":{"acme":{"settings":{"baseURL":"https://acme.test/v1"}}}}`+"\n")
	key := w.store.File("provider_acme")
	for _, dir := range []string{filepath.Dir(key), w.p.StateDir} { // the state folder keeps the probe's record
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(key, []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.Runner.OnCmd(func(c sys.Cmd) bool { return slices.Contains(c.Args, "llm") }).
		Prints("llm: WARNING model m1: no balance. Runs are blocked until the account has credit.\nllm: ok (m1)\n")
	var said warnings
	w.e.Progress = &said
	w.RecordProbes()
	if ok, err := w.testProviders("acme"); err != nil || !ok {
		t.Fatalf("%v %v: %s", ok, err, h.Err.String())
	}
	want := "model m1: no balance. Runs are blocked until the account has credit. Run sudo abox provider test acme to test it again"
	if len(said) != 1 || said[0] != want {
		t.Errorf("warned %q, want %q", said, want)
	}
}
