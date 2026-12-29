package extcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const previewExtension = `{"format": 1, "id": "hi", "version": "1.0.0", "name": "Hi", "description": "A page.", "icon": "icon.png",
  "options": {"greeting": {"type": "string", "default": "hello", "description": "The greeting."}},
  "ops": {"hello": {"summary": "Say hello", "args": {"name": {"type": "string", "description": "Who."}}},
    "status": {"summary": "The status", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"]}},
  "web": {"ops": ["hi.hello", "hi.status", "ext.status", "auth.status"]}}`

const previewPage = "const who: string = \"you\";\nabox.op(\"hi.hello\", { name: who });\n"

func previewFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "hi")
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"extension.json": previewExtension, "main.ts": runMain, "bin/op.ts": "console.log('{}');\n", "icon.png": string(ext.PlaceholderIcon()),
		"page.ts": previewPage, "answers.json": `{"ext.status": {"extensions": [{"id": "hi"}]}}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// previewHarness: a fake Node (24, the strip, the local run answering the op's request) and the preview of hi.
func previewHarness(t *testing.T, r *previewRequest) (*clitest.Harness, *preview, *httptest.Server) {
	t.Helper()
	dir := previewFolder(t)
	h := clitest.New(nil)
	fakeNode(h, "26.1.0", func(c sys.Cmd) sys.Result {
		var request struct {
			Args    map[string]any `json:"args"`
			Options map[string]any `json:"options"`
		}
		data, _ := io.ReadAll(c.Stdin)
		_ = json.Unmarshal(data, &request)
		answer, _ := json.Marshal(map[string]any{"result": map[string]any{"greeting": request.Options["greeting"].(string) + ", " + request.Args["name"].(string)}})
		return sys.Result{Stdout: append(answer, '\n')}
	})
	h.Runner.OnFirst(func(c sys.Cmd) bool { return slices.Contains(c.Args, ext.PageStripJS) }).Responds(func(c sys.Cmd) sys.Result {
		data, _ := io.ReadAll(c.Stdin)
		return sys.Result{Stdout: []byte("// stripped\n" + strings.Replace(string(data), ": string", "", 1))}
	})
	if r.answers != "" {
		r.answers = filepath.Join(dir, r.answers)
	}
	p, err := openPreview(context.Background(), h.Env, r, []string{dir})
	if err != nil {
		t.Fatalf("%v: %s%s", err, h.Out.String(), h.Err.String())
	}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	p.addr = srv.Listener.Addr().String()
	return h, p, srv
}

func get(t *testing.T, srv *httptest.Server, path string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

// The host page frames /x/ID/ as the UI does; the page's files come with the box's CSP, page.ts stripped as the box
// strips it; the kit is the web's own.
func TestExtPreviewServesThePageAsTheBoxFramesIt(t *testing.T) {
	t.Parallel()
	h, _, srv := previewHarness(t, &previewRequest{})
	res, body := get(t, srv, "/", nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Security-Policy") != ext.PreviewHostCSP ||
		!strings.Contains(body, `src="/x/hi/" sandbox="allow-scripts allow-forms" referrerpolicy="no-referrer"`) {
		t.Fatalf("the host page: %d %v\n%s", res.StatusCode, res.Header, body)
	}
	if res, body := get(t, srv, "/preview/host.js", nil); res.StatusCode != 200 || !strings.Contains(body, `fetch("/call"`) {
		t.Errorf("the host's script: %d\n%s", res.StatusCode, body)
	}
	res, body = get(t, srv, "/x/hi/", nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Security-Policy") != ext.PreviewPageCSP || res.Header.Get("X-Frame-Options") != "SAMEORIGIN" ||
		!strings.Contains(body, `<script src="/kit/abox.js"></script>`) || !strings.Contains(body, "<title>Hi</title>") {
		t.Fatalf("the page's shell: %d %v\n%s", res.StatusCode, res.Header, body)
	}
	res, body = get(t, srv, "/x/hi/page.js", map[string]string{"Origin": "null", "Sec-Fetch-Dest": "script"})
	if res.StatusCode != 200 || body != "// stripped\nconst who = \"you\";\nabox.op(\"hi.hello\", { name: who });\n" ||
		res.Header.Get("Content-Type") != "text/javascript; charset=utf-8" || res.Header.Get("Access-Control-Allow-Origin") != "null" ||
		res.Header.Get("Content-Security-Policy") != ext.PreviewPageCSP {
		t.Fatalf("the page's script: %d %v\n%s", res.StatusCode, res.Header, body)
	}
	if !slices.ContainsFunc(h.Runner.Recorded(), func(c systest.FakeCall) bool { return slices.Equal(c.Cmd.Args, ext.PageStripArgs("page.ts")) }) {
		t.Errorf("page.ts is not stripped as the box strips it: %q", h.Runner.Calls())
	}
	web, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "web", "public", "kit", "abox.js"))
	if err != nil {
		t.Fatal(err)
	}
	if res, body := get(t, srv, "/kit/abox.js", nil); res.StatusCode != 200 || body != string(web) {
		t.Errorf("/kit/abox.js is not the web's: %d", res.StatusCode)
	}
	for _, path := range []string{"/x/hi/main.ts", "/x/hi/extension.json", "/kit/stub.js", "/x/other/", "/answers.json"} {
		if res, _ := get(t, srv, path, nil); res.StatusCode != 404 {
			t.Errorf("GET %s = %d, want 404", path, res.StatusCode)
		}
	}
	if res, _ := get(t, srv, "/", map[string]string{"Host": "rebound.example"}); res.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("another host's request = %d", res.StatusCode)
	}
}

func call(t *testing.T, srv *httptest.Server, token string, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/call", strings.NewReader(body))
	if token != "" {
		req.Header.Set("X-Abox-Preview", token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var answer map[string]any
	if err := json.NewDecoder(res.Body).Decode(&answer); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, answer
}

func refusal(answer map[string]any) string {
	if e, ok := answer["error"].(map[string]any); ok && answer["ok"] == false {
		return e["kind"].(string) + ": " + e["message"].(string)
	}
	return ""
}

// A call needs the link's token; the page asks only for what web.ops declares; its own op runs here, a read of the
// box answers from --answers, a hand-off and a poll need a box, a link is printed.
func TestExtPreviewAnswersThePagesCalls(t *testing.T) {
	t.Parallel()
	h, p, srv := previewHarness(t, &previewRequest{answers: "answers.json", set: []string{"greeting=hey"}})
	if code, answer := call(t, srv, "", `{"call": "op", "name": "hi.hello", "args": {"name": "you"}}`); code != 403 || !strings.HasPrefix(refusal(answer), "unauthorized: ") {
		t.Fatalf("no token: %d %v", code, answer)
	}
	if code, _ := call(t, srv, strings.Repeat("0", 64), `{"call": "op", "name": "hi.hello"}`); code != 403 {
		t.Fatalf("a wrong token: %d", code)
	}
	if slices.ContainsFunc(h.Runner.Recorded(), func(c systest.FakeCall) bool { return len(c.Cmd.Args) > 5 && isLocalRun(c.Cmd) }) {
		t.Fatal("a call without the token ran the op")
	}
	code, answer := call(t, srv, p.token, `{"call": "op", "name": "hi.hello", "args": {"name": "you", "return_path": "/x"}}`)
	if code != 200 || answer["ok"] != true || answer["result"].(map[string]any)["greeting"] != "hey, you" {
		t.Fatalf("its own op: %d %v", code, answer)
	}
	request := string(localRunCall(t, h).Stdin)
	if !strings.Contains(request, `"op":"hello"`) || strings.Contains(request, "return_path") {
		t.Errorf("the op's request: %s", request)
	}
	if _, answer := call(t, srv, p.token, `{"call": "op", "name": "ext.status"}`); answer["ok"] != true ||
		answer["result"].(map[string]any)["extensions"].([]any)[0].(map[string]any)["id"] != "hi" {
		t.Errorf("a read from --answers: %v", answer)
	}
	for body, want := range map[string]string{
		`{"call": "op", "name": "auth.status"}`:                         "refused: auth.status: " + p.answersFile + " holds no answer for auth.status.",
		`{"call": "op", "name": "repos.list"}`:                          "refused: this page cannot ask for repos.list because its extension does not declare it",
		`{"call": "op", "name": "hi.status"}`:                           "refused: status runs a command, which runs on a box. Try it there with abox -b BOX ext dev",
		`{"call": "op", "name": "hi.hello", "args": [1]}`:               "refused: the arguments are not an object",
		`{"call": "op", "name": "hi.hello", "args": {"name": 5}}`:       "refused: hi.hello's arguments do not fit: name is not a string",
		`{"call": "op", "name": "hi.hello", "args": {"name": "a\tb"}}`:  "refused: hi.hello's arguments do not fit: name holds a control character",
		`{"call": "op", "name": "hi.hello", "args": {"colour": "red"}}`: `refused: hi.hello's arguments do not fit: "colour" is not one of the operation's arguments`,
		`{"call": "handoff", "name": "hi.hello"}`:                       "refused: a hand-off needs a box: abox -b BOX ext dev DIR",
		`{"call": "poll", "op": "0123456789abcdef"}`:                    "refused: a preview has no hand-off to follow, and a hand-off needs a box: abox -b BOX ext dev DIR",
		`{"call": "openLink", "url": "http://example.com"}`:             "refused: a page can open only https links",
		`{"call": "copy", "text": "ls\nrm"}`:                            "refused: a page copies one line of plain text, with no line break or control character",
		`{"call": "copy", "text": "a\u202eb"}`:                          "refused: a page copies one line of plain text",
		`{"call": "copy"}`:                                              "refused: there is no text to copy",
		`{"call": "copy", "text": "` + strings.Repeat("x", 1001) + `"}`: "refused: a page copies at most 1000 characters",
		`{"call": "nope"}`:                                              "refused: no such call",
	} {
		_, answer := call(t, srv, p.token, body)
		got := refusal(answer)
		if strings.HasPrefix(want, "refused: auth.status: ") {
			want = "refused: " + strings.TrimPrefix(want, "refused: auth.status: ")
		}
		if !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
	if _, answer := call(t, srv, p.token, `{"call": "openLink", "url": "https://example.com/docs"}`); answer["ok"] != true ||
		answer["result"].(map[string]any)["opened"] != false || !strings.Contains(h.Err.String(), "the page asks to open https://example.com/docs\n") {
		t.Errorf("openLink: %v\n%s", answer, h.Err.String())
	}
	if _, answer := call(t, srv, p.token, `{"call": "copy", "text": "sudo abox claude login"}`); answer["ok"] != true ||
		answer["result"].(map[string]any)["copied"] != false || !strings.Contains(h.Err.String(), "the page asks to copy: sudo abox claude login\n") {
		t.Errorf("copy: %v\n%s", answer, h.Err.String())
	}
}

// A page's own op runs as ext run runs it: on Node 25 or later it gets the network only when it declares it.
func TestExtPreviewGivesItsOpsTheNetworkAsExtRunDoes(t *testing.T) {
	t.Parallel()
	for _, network := range []bool{false, true} {
		h, p, srv := previewHarness(t, &previewRequest{})
		o := p.m.Ops["hello"]
		o.Network = network
		p.m.Ops["hello"] = o
		if code, answer := call(t, srv, p.token, `{"call": "op", "name": "hi.hello", "args": {"name": "you"}}`); code != 200 || answer["ok"] != true {
			t.Fatalf("network %v: %d %v", network, code, answer)
		}
		if args := localRunCall(t, h).Cmd.Args; slices.Contains(args, "--allow-net") != network {
			t.Errorf("network %v: the run's words %q", network, args)
		}
	}
}

// /call is a POST only: another method with the token and an op's call runs nothing. Its body is read to
// previewCallMax: a call past it is not JSON, never decoded whole, and runs nothing.
func TestExtPreviewCallIsABoundedPOST(t *testing.T) {
	t.Parallel()
	h, p, srv := previewHarness(t, &previewRequest{set: []string{"greeting=hey"}})
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		req, _ := http.NewRequest(method, srv.URL+"/call", strings.NewReader(`{"call": "op", "name": "hi.hello", "args": {"name": "you"}}`))
		req.Header.Set("X-Abox-Preview", p.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("a %s of /call: %d", method, res.StatusCode)
		}
	}
	big := `{"call": "op", "name": "hi.hello", "args": {"name": "you"}` + strings.Repeat(" ", previewCallMax) + `}`
	if code, answer := call(t, srv, p.token, big); code != http.StatusBadRequest || refusal(answer) != "refused: the call is not JSON" {
		t.Errorf("a call past previewCallMax: %d %v", code, answer)
	}
	if slices.ContainsFunc(h.Runner.Recorded(), func(c systest.FakeCall) bool { return len(c.Cmd.Args) > 5 && isLocalRun(c.Cmd) }) {
		t.Error("a refused call ran the op")
	}
}

// With no --answers, a read of the box is refused naming the flag; a folder with no page is refused.
func TestExtPreviewRefusesWhatItCannotServe(t *testing.T) {
	t.Parallel()
	_, p, srv := previewHarness(t, &previewRequest{})
	if _, answer := call(t, srv, p.token, `{"call": "op", "name": "ext.status"}`); refusal(answer) !=
		`refused: ext.status is the box's, and this preview has no answers. Give its answer with --answers FILE, a JSON file such as {"ext.status": ...}` {
		t.Errorf("no answers: %v", answer)
	}
	dir := runFolder(t)
	h := clitest.New(nil)
	fakeNode(h, "26.1.0", func(sys.Cmd) sys.Result { return sys.Result{} })
	if code, out := previewIt(h, dir); code != 2 || !strings.Contains(out, "extension hi has no page. A page is web/index.html, or page.ts or page.js in the folder's root") {
		t.Errorf("no page: %d %s", code, out)
	}
	bad := filepath.Join(t.TempDir(), "answers.json")
	_ = os.WriteFile(bad, []byte(`{"status": 1}`), 0o644)
	if code, out := previewIt(h, previewFolder(t), "--answers", bad); code != 2 || !strings.Contains(out, `"status" is not an operation's name`) {
		t.Errorf("bad answers: %d %s", code, out)
	}
}

func previewIt(h *clitest.Harness, args ...string) (int, string) {
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, append([]string{"ext", "preview"}, args...)...)
	return code, h.Out.String() + h.Err.String()
}

// The verb prints the link with its token, serves the host page there, and stops on Ctrl-C.
func TestExtPreviewPrintsItsLinkAndStops(t *testing.T) {
	t.Parallel()
	dir := previewFolder(t)
	h := clitest.New(nil)
	fakeNode(h, "26.1.0", func(sys.Cmd) sys.Result { return sys.Result{} })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := cli.NewRegistry()
	Register(reg, nil)
	done := make(chan int, 1)
	go func() { done <- h.RunContext(ctx, reg, "ext", "preview", dir) }()
	link := regexp.MustCompile(`(http://127\.0\.0\.1:\d+/)#grant=([0-9a-f]{64})\n`)
	var m [][]byte
	for deadline := time.Now().Add(10 * time.Second); m == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		m = link.FindSubmatch(h.Out.Bytes())
	}
	if m == nil {
		t.Fatalf("no link printed: %s %s", h.Out.String(), h.Err.String())
	}
	res, err := http.Get(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !bytes.Contains(body, []byte(`src="/x/hi/"`)) {
		t.Errorf("the host page: %d %s", res.StatusCode, body)
	}
	req, _ := http.NewRequest(http.MethodPost, string(m[1])+"call", strings.NewReader(`{"call": "handoff", "name": "hi.hello"}`))
	req.Header.Set("X-Abox-Preview", string(m[2]))
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Errorf("the printed token is not the server's: %v %v", res, err)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(h.Out.String(), "preview stopped") {
			t.Errorf("stopped: %d %s %s", code, h.Out.String(), h.Err.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the preview does not stop on Ctrl-C")
	}
}

// With this machine's Node: page.ts stripped for real, and the page's own op run for real with --set.
func TestExtPreviewRunsThePageForReal(t *testing.T) {
	t.Parallel()
	stripsTypes(t)
	dir := previewFolder(t)
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir()})
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "node" }).Responds(func(c sys.Cmd) sys.Result {
		res, err := sys.OSRunner{}.Run(context.Background(), c)
		if err != nil {
			t.Errorf("%q: %v", c.Args, err)
		}
		return res
	})
	p, err := openPreview(context.Background(), h.Env, &previewRequest{set: []string{"greeting=hey"}}, []string{dir})
	if err != nil {
		t.Fatalf("%v: %s%s", err, h.Out.String(), h.Err.String())
	}
	srv := httptest.NewServer(p)
	defer srv.Close()
	p.addr = srv.Listener.Addr().String()
	if res, body := get(t, srv, "/x/hi/page.js", nil); res.StatusCode != 200 || strings.Contains(body, ": string") || !strings.Contains(body, `abox.op("hi.hello", { name: who });`) {
		t.Errorf("page.ts stripped: %d\n%s", res.StatusCode, body)
	}
	if _, answer := call(t, srv, p.token, `{"call": "op", "name": "hi.hello", "args": {"name": "you"}}`); answer["ok"] != true ||
		answer["result"].(map[string]any)["greeting"] != "hey, you!" {
		t.Errorf("its own op: %v\n%s", answer, h.Err.String())
	}
}
