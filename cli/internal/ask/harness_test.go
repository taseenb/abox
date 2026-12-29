package ask_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// fakeHarness answers POST /ask as status with body, and keeps what it was asked.
type fakeHarness struct {
	status int
	body   string
	asked  []ask.Request
	seen   []string
}

func (f *fakeHarness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.seen = append(f.seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type"))
	data, _ := io.ReadAll(r.Body)
	var req ask.Request
	_ = json.Unmarshal(data, &req)
	f.asked = append(f.asked, req)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.status)
	_, _ = io.WriteString(w, f.body)
}

func serve(t *testing.T, f *fakeHarness) ask.Harness {
	t.Helper()
	sock := filepath.Join(contracttest.ShortDir(t), "h.sock")
	contracttest.Serve(t, sock, f)
	return ask.Harness{ID: "h", Socket: sock}
}

func TestTheHarnessAnswers(t *testing.T) {
	f := &fakeHarness{status: 200, body: `{"text":"Run **abox repos add**.","model":"acme/big#high","costUSD":0.0123,"unpriced":false}`}
	h := serve(t, f)
	got, err := h.Ask(context.Background(), ask.Request{Question: "how?", Context: "<box>\n</box>\n", Model: "acme/big#high"})
	if err != nil {
		t.Fatal(err)
	}
	if got != (ask.Answer{Text: "Run **abox repos add**.", Model: "acme/big#high", CostUSD: 0.0123}) {
		t.Errorf("%+v", got)
	}
	if len(f.asked) != 1 || f.asked[0] != (ask.Request{Question: "how?", Context: "<box>\n</box>\n", Model: "acme/big#high"}) ||
		f.seen[0] != "POST /ask application/json" {
		t.Errorf("asked %+v, seen %q", f.asked, f.seen)
	}
	f.body = `{"text":"t","model":"acme/big","costUSD":0.5,"unpriced":true}`
	if got, err := h.Ask(context.Background(), ask.Request{Question: "q", Model: "acme/big"}); err != nil || got.CostUSD != 0 || !got.Unpriced {
		t.Errorf("unpriced: %+v %v", got, err)
	}
}

// A refusal or a failure is one plain line, the next command in a refusal; a harness without the operation says so.
// Which is which is the harness's kind, never its words: `failed` is the model's failure (a provider's error, a rate
// limit, an overload, no answer in time), any other kind abox's refusal (signed out, no model, busy, too long).
func TestTheHarnessRefusalsArePlain(t *testing.T) {
	const refused, failed, other = "refused", "failed", "other"
	for _, c := range []struct {
		name   string
		status int
		body   string
		want   string
		is     string
	}{
		{"no operation", 404, `{"error":"POST /ask is not an operation of agent-harness@1","kind":"rejected"}`, "this box's harness does not answer questions", refused},
		{"no route at all", 405, ``, "this box's harness does not answer questions", refused},
		{"a model it cannot run", 422, `{"error":"no such model","kind":"model_unusable"}`,
			"the model acme/big cannot answer: no such model. Run sudo abox model set abox REF to choose another", refused},
		{"busy", 503, `{"error":"another question is being answered: ask again in a moment","kind":"unavailable"}`,
			"another question is being answered: ask again in a moment", refused},
		{"too long", 422, `{"error":"the question is over 4000 characters","kind":"rejected","hint":"ask a shorter one"}`,
			"the question is over 4000 characters (ask a shorter one)", refused},
		{"signed out", 422, `{"error":"the model's provider refused this box's sign-in or key: Invalid API key","kind":"rejected"}`,
			"the model's provider refused this box's sign-in or key: Invalid API key", refused},
		{"the model's error", 502, `{"error":"the model did not answer: API Error: 529 overloaded","kind":"failed"}`,
			"the model did not answer: API Error: 529 overloaded", failed},
		{"no answer in time", 502, `{"error":"no answer within 120 s: ask again","kind":"failed"}`, "no answer within 120 s: ask again", failed},
		// a failure whose words name a command is still the model's failure
		{"words of a refusal", 502, `{"error":"the model did not answer: abox model set abox REF","kind":"failed"}`, "abox model set abox REF", failed},
		{"no body", 500, `oops`, "the harness answered HTTP 500", other},
		{"not the answer", 200, `[1]`, "the harness h's answer does not have the expected form", other},
		{"no model", 200, `{"text":"t","model":"","costUSD":0}`, "does not name the model that answered", other},
		{"a negative cost", 200, `{"text":"t","model":"acme/big","costUSD":-1}`, "has no valid cost", other},
		{"a text too long", 200, `{"text":"` + strings.Repeat("x", ask.TextMax+1) + `","model":"acme/big","costUSD":0}`, "longer than 65536 bytes", other},
		// an answer over 1 MiB is read no further and said so, never parsed from its cut
		{"an answer too long", 200, `{"text":"` + strings.Repeat("x", 1<<20) + `","model":"acme/big","costUSD":0}`, "the harness h's answer is longer than 1048576 bytes", other},
	} {
		h := serve(t, &fakeHarness{status: c.status, body: c.body})
		_, err := h.Ask(context.Background(), ask.Request{Question: "q", Model: "acme/big"})
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %v", c.name, err)
		}
		if c.status == 404 && !errors.Is(err, ask.ErrNoAsk) {
			t.Errorf("%s: not ErrNoAsk", c.name)
		}
		var refusal *ask.Refusal
		var failure *ask.Failure
		if got := map[bool]string{true: refused}[errors.As(err, &refusal)] + map[bool]string{true: failed}[errors.As(err, &failure)]; got != c.is && !(got == "" && c.is == other) {
			t.Errorf("%s: %q is %q, want %q", c.name, err, got, c.is)
		}
	}
	// a harness that is not reached (down) is abox's refusal too, once its socket's wait ended
	defer ask.SetDialWait(50*time.Millisecond, 10*time.Millisecond)()
	h := ask.Harness{ID: "h", Socket: filepath.Join(contracttest.ShortDir(t), "none.sock")}
	_, err := h.Ask(context.Background(), ask.Request{Question: "q", Model: "acme/big"})
	var refusal *ask.Refusal
	if err == nil || !errors.As(err, &refusal) || err.Error() != "the harness h does not answer. Run sudo abox doctor to see why" {
		t.Errorf("no socket: %v", err)
	}
}

// A model the harness cannot run is named once, and the fix fits where the model came from: --model says to pass
// another or leave it out; the box's setting names the command that sets it. Other refusals keep their words.
func TestAModelRefusalFitsItsOrigin(t *testing.T) {
	const flag, setting = ". Pass another model with --model, or leave --model out to use the box's model", ". Run sudo abox model set abox REF to choose another"
	for _, c := range []struct {
		name, model, body string
		chosen            bool
		want              string
	}{
		{"the flag's typo", "deepseek/typo", `{"error":"deepseek/typo is not enabled on the server","kind":"model_unusable"}`, true,
			"the model deepseek/typo cannot answer: it is not enabled on the server" + flag},
		{"the setting's typo", "deepseek/typo", `{"error":"deepseek/typo is not enabled on the server","kind":"model_unusable"}`, false,
			"the model deepseek/typo cannot answer: it is not enabled on the server" + setting},
		{"a variant", "deepseek/flash#max", `{"error":"deepseek/flash has no variant max on the server","kind":"model_unusable"}`, true,
			"the model deepseek/flash#max cannot answer: it has no variant max on the server" + flag},
		{"Claude's words", "anthropic/typo", `{"error":"typo is not one of Claude's models (claude-sonnet-5-5)","kind":"model_unusable"}`, true,
			"the model anthropic/typo cannot answer: typo is not one of Claude's models (claude-sonnet-5-5)" + flag},
		{"another refusal", "deepseek/typo", `{"error":"another question is being answered","kind":"unavailable"}`, true,
			"another question is being answered"},
	} {
		h := serve(t, &fakeHarness{status: 422, body: c.body})
		_, err := h.Ask(context.Background(), ask.Request{Question: "q", Model: c.model, Chosen: c.chosen})
		var refusal *ask.Refusal
		if err == nil || err.Error() != c.want || !errors.As(err, &refusal) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// A socket that does not answer yet (its harness restarting) is dialled again every dialPoll within dialWait: a harness
// that comes back within it answers the question; a cancel ends the wait at once.
func TestTheHarnessSocketIsWaitedFor(t *testing.T) {
	defer ask.SetDialWait(5*time.Second, 10*time.Millisecond)()
	dir := contracttest.ShortDir(t)
	sock := filepath.Join(dir, "late.sock")
	dials := 0
	h := ask.Harness{ID: "h", Socket: sock, Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials++
		if dials == 3 {
			contracttest.Serve(t, sock, &fakeHarness{status: 200, body: `{"text":"Back.","model":"acme/big","costUSD":0}`})
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	got, err := h.Ask(context.Background(), ask.Request{Question: "q", Model: "acme/big"})
	if err != nil || got.Text != "Back." || dials != 3 {
		t.Fatalf("%+v %v after %d dials", got, err, dials)
	}
	ctx, cancel := context.WithCancel(context.Background())
	never := ask.Harness{ID: "h", Socket: filepath.Join(dir, "none.sock"), Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		cancel()
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	started := time.Now()
	if _, err := never.Ask(ctx, ask.Request{Question: "q", Model: "acme/big"}); !errors.Is(err, context.Canceled) || time.Since(started) > time.Second {
		t.Errorf("a cancel during the wait: %v after %s", err, time.Since(started))
	}
}

// Only a socket a restart leaves (none yet, none listening) is dialled again: a dial refused for another reason (a
// permission, a path that is no socket) is the refusal at once, not 5 s later.
func TestOnlyARestartingSocketIsWaitedFor(t *testing.T) {
	defer ask.SetDialWait(5*time.Second, 10*time.Millisecond)()
	for _, errno := range []syscall.Errno{syscall.EACCES, syscall.ENOTSOCK} {
		dials := 0
		h := ask.Harness{ID: "h", Socket: "/run/abox/h.sock", Dial: func(context.Context, string, string) (net.Conn, error) {
			dials++
			return nil, &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", errno)}
		}}
		started := time.Now()
		_, err := h.Ask(context.Background(), ask.Request{Question: "q", Model: "acme/big"})
		var refusal *ask.Refusal
		if !errors.As(err, &refusal) || dials != 1 || time.Since(started) > time.Second {
			t.Errorf("%v: %v after %d dials, %s", errno, err, dials, time.Since(started))
		}
	}
	dials := 0
	refused := ask.Harness{ID: "h", Socket: "/run/abox/h.sock", Dial: func(context.Context, string, string) (net.Conn, error) {
		dials++
		return nil, &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	}}
	defer ask.SetDialWait(100*time.Millisecond, 10*time.Millisecond)()
	if _, err := refused.Ask(context.Background(), ask.Request{Question: "q", Model: "acme/big"}); err == nil || dials < 3 {
		t.Errorf("a socket none listens on: %v after %d dials, want it dialled again", err, dials)
	}
}

// The harness's socket is its agent-harness@1 socket under the box's root; the test build follows a link to its folder.
func TestTheHarnessIsItsContractsSocket(t *testing.T) {
	root := t.TempDir()
	p := box.Paths{Root: root}
	want := root + ext.SvcSocket("h", ext.HarnessContract)
	if got := ask.HarnessOf(sys.OSFS{}, p, "h"); got.Socket != want || got.ID != "h" {
		t.Errorf("%+v, want %s", got, want)
	}
	short := contracttest.ShortDir(t)
	folder := root + ext.SvcFolder(ext.HarnessContract)
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(short, folder); err != nil {
		t.Fatal(err)
	}
	if got := ask.HarnessOf(sys.OSFS{}, p, "h"); got.Socket != short+"/h.sock" {
		t.Errorf("through the link: %s", got.Socket)
	}
}

// halfAnswer sends the answer's first bytes, then holds the rest until the request ends.
type halfAnswer struct{ sent chan struct{} }

func (f halfAnswer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"text":"Run`)
	w.(http.Flusher).Flush()
	close(f.sent)
	<-r.Context().Done()
}

// A cancel (Ctrl-C, the web's Stop) that comes while the answer is read is a cancel, which ops audits as cancelled,
// never "the answer was cut short".
func TestACancelWhileTheAnswerIsReadIsACancel(t *testing.T) {
	f := halfAnswer{sent: make(chan struct{})}
	sock := filepath.Join(contracttest.ShortDir(t), "h.sock")
	contracttest.Serve(t, sock, f)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-f.sent
		time.Sleep(100 * time.Millisecond) // the headers are in: Ask reads the body
		cancel()
	}()
	_, err := ask.Harness{ID: "h", Socket: sock}.Ask(ctx, ask.Request{Question: "how?", Model: "acme/big#high"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("a cancel while the answer is read: %v", err)
	}
}

// silentHarness reads the question and answers nothing until the request ends.
type silentHarness struct{}

func (silentHarness) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	<-r.Context().Done()
}

// No answer before the deadline is a failure that says so (no answer in time), never a refusal ("does not answer") and
// never a cancel.
func TestTheHarnessGivingNoAnswerInTimeIsAFailure(t *testing.T) {
	sock := filepath.Join(contracttest.ShortDir(t), "h.sock")
	contracttest.Serve(t, sock, silentHarness{})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := ask.Harness{ID: "h", Socket: sock}.Ask(ctx, ask.Request{Question: "q", Model: "acme/big"})
	var refusal *ask.Refusal
	if err == nil || errors.As(err, &refusal) || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "the harness h gave no answer in 150 s") {
		t.Errorf("no answer in time: %v", err)
	}
}
