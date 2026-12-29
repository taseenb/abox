package admin_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/ext"
)

// sseHarness: the box's harness answering ask_stream with two deltas and the answer.
type sseHarness struct{}

func (sseHarness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	if r.URL.Path != "/ask/stream" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"Run abox \"}\n\nevent: delta\ndata: {\"text\":\"repos add.\"}\n\n"+
		"event: answer\ndata: {\"model\":\"acme/big\",\"costUSD\":0.01,\"unpriced\":false}\n\n")
}

// A streaming operation: its event lines on standard output as they come, the final line last, exit 0.
func TestInternalOpStreamsItsEvents(t *testing.T) {
	h, reg, root := opBox(t)
	fixture := clitest.ReleaseHarness(box.DefaultHarness())
	clitest.ActiveHarness(t, root, fixture, "abox-harness.service")
	config := `{"schema_version": 4, "extensions": {"` + fixture.ID + `": {"models": {"default": "acme/big"}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	short := contracttest.ShortDir(t)
	contracttest.Serve(t, filepath.Join(short, fixture.ID+".sock"), sseHarness{})
	folder := root + ext.SvcFolder(ext.HarnessContract)
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(short, folder); err != nil {
		t.Fatal(err)
	}
	h.Runner.On("systemctl").Exits(1)
	h.Env.In = strings.NewReader(`{"question":"how?"}` + "\n")
	code := h.Run(reg, "admin", "op", "abox.ask_stream")
	var lines []string
	for _, l := range strings.Split(strings.TrimSuffix(h.Out.String(), "\n"), "\n") {
		if l != `{"id":"","beat":true}` {
			lines = append(lines, l)
		}
	}
	// the box's mask gives words as they end: "add." waits for the answer's end
	want := []string{`{"id":"","event":{"delta":"Run abox "}}`, `{"id":"","event":{"delta":"repos "}}`, `{"id":"","event":{"delta":"add."}}`,
		`{"id":"","event":{"answer":{"text":"Run abox repos add.","model":"acme/big","costUSD":0.01,"unpriced":false}}}`,
		`{"id":"","ok":true,"result":{"end":"done"}}`}
	if code != 0 || strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("exit %d:\n%s\n(stderr %q)", code, strings.Join(lines, "\n"), h.Err.String())
	}
}

// A client's going (sshd closes the output) ends a stream within a beat of a second: journalctl is stopped.
func TestInternalOpStreamEndsWhenItsClientGoes(t *testing.T) {
	h, reg, _ := opBox(t)
	out := &socketOut{wrote: make(chan string, 8)}
	h.Env.Out = out
	runner := &followRunner{stopped: make(chan struct{})}
	h.Env.Runner = runner
	h.Env.In = strings.NewReader("{}\n")
	exit := make(chan int, 1)
	go func() { exit <- h.Run(reg, "admin", "op", "journal.follow") }()
	select {
	case first := <-out.wrote:
		if !strings.HasPrefix(first, `{"id":"","event":{"entry":`) {
			t.Fatalf("the first line %q", first)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	out.close()
	select {
	case code := <-exit:
		if code == 0 {
			t.Error("exit 0: the final line could not be written")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the operation outlived its client")
	}
	select {
	case <-runner.stopped:
	default:
		t.Error("journalctl was not stopped")
	}
}
