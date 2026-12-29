package extcmd

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `abox ext preview DIR [--answers FILE] [--set K=V]`: an extension's page served on 127.0.0.1 (a random port, a random
// token in the printed link) as a box frames it, until Ctrl-C; no box, no root, no consent. The host page
// (authoring/preview) is the page's broker: each call comes to POST /call with the token. The extension's own op runs
// on this machine as ext run runs it, a read of the box answers from --answers, a hand-off and a poll are refused (they
// need a box), and a link the page asks to open is printed on the terminal. Page files are read (and a .ts stripped)
// on each request, so a reload shows an edit; a change to extension.json needs a new preview.

const previewCallMax = 1 << 20

type previewRequest struct {
	answers string
	set     []string
}

func previewCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "preview"},
		Args:    "DIR",
		Summary: "preview an extension's page on this machine",
		Long:    "Serves DIR's page as a box frames it, until Ctrl-C. Its ops run here.",
		Examples: []string{
			"abox ext preview my-ext --answers reads.json",
		},
		Where:  cli.Anywhere,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *previewRequest) {
		fs.StringVar(&r.answers, "answers", "", "a JSON `FILE` of each read's answer")
		fs.Func("set", "an option, `KEY=VALUE` (repeatable)", func(s string) error {
			r.set = append(r.set, s)
			return nil
		})
	}, func(ctx context.Context, e *cli.Env, r *previewRequest, args []string) (cli.Result, error) {
		p, err := openPreview(ctx, e, r, args)
		if err != nil {
			return nil, err
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("cannot listen on 127.0.0.1: %w", err)
		}
		p.addr = ln.Addr().String()
		srv := &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
		served := make(chan error, 1)
		go func() { served <- srv.Serve(ln) }()
		base := "http://" + p.addr + "/"
		fmt.Fprintf(e.Err, "the page of %s, served on this machine until Ctrl-C. Open this link:\n", p.m.ID)
		if err := sys.PrintLink(e.Out, base, secret.New([]byte(p.token)), ""); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
		case err := <-served:
			return nil, fmt.Errorf("the preview server stopped: %w", err)
		}
		shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
		return cli.Say("preview stopped"), nil
	})
}

// preview: the server of one extension's page.
type preview struct {
	e           *cli.Env
	node        string
	net         bool // node closes the network unless allowed (localNode)
	m           *ext.Manifest
	src         string
	options     map[string]any
	answers     map[string]json.RawMessage
	answersFile string
	token       string
	// addr: the listener's; a request naming another host (a name rebound to 127.0.0.1) is refused
	addr string
}

// openPreview: the folder validated as ext run validates it, with a page; the options, the answers and a fresh token.
func openPreview(ctx context.Context, e *cli.Env, r *previewRequest, args []string) (*preview, error) {
	if len(args) != 1 {
		return nil, flow.Usagef("ext preview takes an extension's folder")
	}
	node := nodeOf(ctx, e)
	net, err := localNode(ctx, e, node)
	if err != nil {
		return nil, err
	}
	src := filepath.Clean(args[0])
	m, err := runnable(ctx, e, src, "preview")
	if err != nil {
		return nil, err
	}
	if !m.HasPage() {
		return nil, flow.Usagef("extension %s has no page. A page is web/index.html, or page.ts or page.js in the folder's root", m.ID)
	}
	options, err := runOptions(m, r.set)
	if err != nil {
		return nil, err
	}
	answers := map[string]json.RawMessage{}
	if r.answers != "" {
		data, err := e.FS.ReadFileLimit(r.answers, ext.PreviewAnswersMax+1)
		switch {
		case err != nil:
			return nil, flow.Usagef("--answers %s cannot be read", r.answers)
		case len(data) > ext.PreviewAnswersMax:
			return nil, flow.Usagef("--answers %s is larger than %d KiB", r.answers, ext.PreviewAnswersMax>>10)
		}
		if answers, err = ext.PreviewAnswers(data); err != nil {
			return nil, flow.Usagef("--answers %s: %v", r.answers, err)
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("ext preview: no token: %w", err)
	}
	return &preview{e: e, node: node, net: net, m: m, src: src, options: options, answers: answers, answersFile: r.answers, token: hex.EncodeToString(raw)}, nil
}

func (p *preview) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if req.Host != p.addr {
		http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
		return
	}
	if req.URL.Path == "/call" {
		p.call(w, req)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		http.Error(w, "read-only", http.StatusMethodNotAllowed)
		return
	}
	rest, isPage := strings.CutPrefix(req.URL.Path, "/x/"+p.m.ID+"/")
	kit, isKit := strings.CutPrefix(req.URL.Path, "/kit/")
	switch {
	case req.URL.Path == "/":
		h.Set("Content-Security-Policy", ext.PreviewHostCSP)
		h.Set("X-Frame-Options", "DENY")
		send(w, req, "index.html", ext.PreviewHost(p.m))
	case req.URL.Path == "/preview/host.js":
		send(w, req, "host.js", ext.PreviewHostScript())
	case isKit:
		data, ok := ext.PreviewKit(kit)
		if !ok {
			http.NotFound(w, req)
			return
		}
		send(w, req, kit, data)
	case isPage:
		p.page(w, req, rest)
	default:
		http.NotFound(w, req)
	}
}

func send(w http.ResponseWriter, req *http.Request, name string, data []byte) {
	w.Header().Set("Content-Type", ext.PreviewType(name))
	w.WriteHeader(http.StatusOK)
	if req.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// page: one of the page's files as the box places and serves it (runner/src/web/server.ts servePage): the box's CSP;
// a module script's CORS fetch from the page's opaque origin is answered.
func (p *preview) page(w http.ResponseWriter, req *http.Request, rel string) {
	if rel == "" {
		rel = ext.PageIndex
	}
	if !slices.Contains(p.m.Page, rel) {
		http.NotFound(w, req)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", ext.PreviewPageCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Vary", "Origin, Sec-Fetch-Dest")
	if req.Header.Get("Origin") == "null" && req.Header.Get("Sec-Fetch-Dest") == "script" {
		h.Set("Access-Control-Allow-Origin", "null")
	}
	data, err := p.pageFile(req.Context(), rel)
	if err != nil {
		fmt.Fprintf(p.e.Err, "the page's %s: %v\n", rel, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	send(w, req, rel, data)
}

// pageFile: the page's file rel, read now: the shell for a one-script page's index.html, a .ts stripped of its types
// by Node as the box strips it (ext.PageStripArgs).
func (p *preview) pageFile(ctx context.Context, rel string) ([]byte, error) {
	src := p.m.PageSource(rel)
	if src == "" {
		return p.m.PageShell(), nil
	}
	data, err := p.e.FS.ReadFileLimit(filepath.Join(p.src, filepath.FromSlash(src)), ext.PageBytesMax+1)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", src, err)
	}
	if !ext.PageStripped(src) {
		return data, nil
	}
	res, err := p.e.Runner.Run(ctx, sys.Cmd{Name: p.node, Args: ext.PageStripArgs(src), Stdin: bytes.NewReader(data), CleanEnv: true, Timeout: exportsTimeout})
	switch {
	case !res.OK() && len(res.Stderr) > 0:
		return nil, fmt.Errorf("its TypeScript cannot be stripped: %s", lastLine(res.Stderr))
	case err != nil:
		return nil, fmt.Errorf("%s cannot be stripped: %w", src, err)
	case !res.OK():
		return nil, fmt.Errorf("%s cannot be stripped: Node exits with code %d", src, res.ExitCode)
	}
	return res.Stdout, nil
}

// previewFailure: a call's refusal or failure, as the box's broker answers it ({kind, message}).
type previewFailure struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func (f *previewFailure) Error() string { return f.Message }

func refusedCall(format string, a ...any) error {
	return &previewFailure{Kind: "refused", Message: fmt.Sprintf(format, a...)}
}

type previewCall struct {
	Call string          `json:"call"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
	URL  string          `json:"url"`
	Text *string         `json:"text"`
}

// call: POST /call from the host page, with the link's token (else 403, nothing run); answered {ok, result|error}.
func (p *preview) call(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Header.Get("X-Abox-Preview")), []byte(p.token)) != 1 {
		reply(w, http.StatusForbidden, nil, &previewFailure{Kind: "unauthorized", Message: "the call does not carry this preview's token: open the link abox ext preview printed"})
		return
	}
	var c previewCall
	if err := json.NewDecoder(io.LimitReader(req.Body, previewCallMax)).Decode(&c); err != nil {
		reply(w, http.StatusBadRequest, nil, refusedCall("the call is not JSON"))
		return
	}
	result, err := p.answer(req.Context(), c)
	reply(w, http.StatusOK, result, err)
}

func reply(w http.ResponseWriter, status int, result any, err error) {
	body := map[string]any{"ok": true, "result": result}
	if err != nil {
		var f *previewFailure
		if !errors.As(err, &f) {
			f = &previewFailure{Kind: "http", Message: err.Error()}
		}
		body = map[string]any{"ok": false, "error": f}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// answer: one call, as the box's broker (web/src/lib/page-broker.ts) would answer it, with no box behind it.
func (p *preview) answer(ctx context.Context, c previewCall) (any, error) {
	switch c.Call {
	case "op":
		if !slices.Contains(p.m.PageOps(), c.Name) {
			name := cmp.Or(c.Name, "that")
			return nil, refusedCall("this page cannot ask for %s because its extension does not declare it", name)
		}
		var args map[string]any
		if len(c.Args) > 0 && string(c.Args) != "null" && json.Unmarshal(c.Args, &args) != nil {
			return nil, refusedCall("the arguments are not an object")
		}
		delete(args, "return_path")
		if id, name, _ := strings.Cut(c.Name, "."); id == p.m.ID {
			return p.ownOp(ctx, name, args)
		}
		if answer, ok := p.answers[c.Name]; ok {
			return answer, nil
		}
		if p.answersFile == "" {
			return nil, refusedCall(`%s is the box's, and this preview has no answers. Give its answer with --answers FILE, a JSON file such as {"%s": ...}`, c.Name, c.Name)
		}
		return nil, refusedCall(`%s holds no answer for %s. Add one, such as "%s": ..., then reload the page`, p.answersFile, c.Name, c.Name)
	case "handoff":
		return nil, refusedCall("%s", ext.PreviewHandoff)
	case "poll":
		return nil, refusedCall("a preview has no hand-off to follow, and %s", ext.PreviewHandoff)
	case "openLink":
		u, err := url.Parse(c.URL)
		switch {
		case err != nil || len(c.URL) > 2048:
			return nil, refusedCall("the link is not a URL")
		case u.Scheme != "https":
			return nil, refusedCall("a page can open only https links")
		case u.User != nil:
			return nil, refusedCall("a page's link cannot contain a user name or password")
		}
		fmt.Fprintf(p.e.Err, "the page asks to open %s\n", u.String())
		return map[string]bool{"opened": false}, nil
	case "copy":
		if why := copyRefusal(c.Text); why != "" {
			return nil, refusedCall("%s", why)
		}
		fmt.Fprintf(p.e.Err, "the page asks to copy: %s\n", *c.Text)
		return map[string]bool{"copied": false}, nil
	}
	return nil, refusedCall("no such call")
}

// notPlain: a line break, a control character, a bidirectional override (the UI's copyRefusal, page-broker.ts).
var notPlain = regexp.MustCompile(`[\x{0000}-\x{001f}\x{007f}-\x{009f}\x{2028}\x{2029}\x{202a}-\x{202e}\x{2066}-\x{2069}]`)

// copyRefusal: why the box's UI copies no page's text ("" when it copies it): one line of plain text, 1 to 1000
// characters (UTF-16 units, as the UI counts).
func copyRefusal(text *string) string {
	switch {
	case text == nil || *text == "":
		return "there is no text to copy"
	case len(utf16.Encode([]rune(*text))) > 1000:
		return "a page copies at most 1000 characters"
	case notPlain.MatchString(*text):
		return "a page copies one line of plain text, with no line break or control character"
	}
	return ""
}

// ownOp: the extension's own op, run on this machine as ext run runs it; what a box would seal or set is named on the
// terminal, never applied.
func (p *preview) ownOp(ctx context.Context, name string, args map[string]any) (any, error) {
	if err := declaredExport(p.m, p.src, ext.KindOp, name); err != nil {
		return nil, refusedCall("%v", err)
	}
	if args == nil {
		args = map[string]any{}
	}
	// as the box checks a page's op (ext.DecodeOpArgs: the declared args, their type, max_len, enum, pattern)
	if err := ext.DecodeOpArgs(p.m.Ops[name], args); err != nil {
		return nil, refusedCall("%s's arguments do not fit: %v", ext.OpName(p.m.ID, name), err)
	}
	request, err := json.Marshal(map[string]any{"op": name, "args": args, "options": p.options, "box": map[string]any{}})
	if err != nil {
		return nil, err
	}
	c, done, err := localCmd(p.e, p.node, p.net, p.m, p.src, ext.KindOp, name, p.options)
	if err != nil {
		return nil, err
	}
	defer done()
	out, err := localOp(ctx, p.e, p.m, name, c, request)
	if err != nil {
		return nil, err
	}
	for _, k := range out.WouldSeal {
		fmt.Fprintf(p.e.Err, "%s would seal %s\n", out.Op, k)
	}
	for _, k := range out.WouldSet {
		fmt.Fprintf(p.e.Err, "%s would set %s\n", out.Op, k)
	}
	return out.Result, nil
}
