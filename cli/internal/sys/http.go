package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/secret"
)

// HTTP is the box's reach to the network: no answer is an error; any answer, whatever its status, an HTTPResponse.
type HTTP interface {
	Do(ctx context.Context, req HTTPRequest) (HTTPResponse, error)
}

type HTTPRequest struct {
	Method string // "" is GET
	URL    string
	Header map[string]string
	// Bearer is sent as `Authorization: Bearer ...` and nowhere else (no error, log, argv or environment).
	Bearer  secret.Secret
	Body    []byte
	Timeout time.Duration
	Follow  bool
	// Retries: a timeout or a 408, 429, 500, 502, 503, 504 is retried after 1, 2, 4 ... s; a refused connection is not.
	Retries int // a name that does not resolve is transient too, as curl's CURLE_COULDNT_RESOLVE_HOST
	ToFile  string
	MaxBody int64
}

const DefaultMaxBody = 8 << 20

const failedBodyMax = 1 << 20

type HTTPResponse struct {
	Code int
	Body []byte

	retryAfter time.Duration // a transient answer's Retry-After, the wait before the next attempt
}

const retryAfterMax = time.Minute

func (r HTTPResponse) OK() bool { return r.Code > 0 && r.Code < 400 }

// NewHTTP is always the test stub under ABOX_TEST=1: nothing under test may reach the network.
func NewHTTP(getenv func(string) string) HTTP {
	if testhooks.Test(getenv) {
		return StubViaRunner{}
	}
	return NetHTTP{}
}

type StubViaRunner struct{}

func (StubViaRunner) Do(_ context.Context, req HTTPRequest) (HTTPResponse, error) {
	return HTTPResponse{}, fmt.Errorf("%s %s: the test stub is reached through Session.Web", req.method(), req.URL)
}

type noHTTP struct{}

func (noHTTP) Do(_ context.Context, req HTTPRequest) (HTTPResponse, error) {
	return HTTPResponse{}, fmt.Errorf("%s %s: this session has no HTTP client", req.method(), req.URL)
}

func (s Session) Web() HTTP {
	switch h := s.HTTP.(type) {
	case nil:
		return noHTTP{}
	case StubViaRunner:
		return StubHTTP{Runner: s.Runner}
	case HTTPStopAfter:
		if _, ok := h.HTTP.(StubViaRunner); ok {
			return HTTPStopAfter{HTTP: StubHTTP{Runner: s.Runner}, Stop: h.Stop}
		}
	}
	return s.HTTP
}

// Stubbed: the session's network is the test suites' stub (ABOX_TEST=1), so nothing it asks may reach a real socket.
func (s Session) Stubbed() bool {
	switch h := s.HTTP.(type) {
	case StubViaRunner:
		return true
	case HTTPStopAfter:
		_, ok := h.HTTP.(StubViaRunner)
		return ok
	}
	return false
}

func (req HTTPRequest) method() string {
	if req.Method == "" {
		return http.MethodGet
	}
	return req.Method
}

func (req HTTPRequest) maxBody() int64 {
	if req.MaxBody > 0 {
		return req.MaxBody
	}
	return DefaultMaxBody
}

func retryable(code int) bool {
	switch code {
	case 408, 429, 500, 502, 503, 504:
		return true
	}
	return false
}

func retries(ctx context.Context, req HTTPRequest, sleep func(context.Context, time.Duration) error,
	once func() (HTTPResponse, error, bool)) (HTTPResponse, error) {
	delay := time.Second
	for attempt := 0; ; attempt++ {
		res, err, again := once()
		if !again || attempt >= req.Retries {
			return res, err
		}
		wait := delay // the answer's Retry-After when it gave one, else the wait that doubles on every attempt (curl's)
		if res.retryAfter > 0 {
			wait = res.retryAfter
		}
		delay *= 2
		if sleep(ctx, wait) != nil {
			return res, err
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type NetHTTP struct {
	Transport http.RoundTripper
	Sleep     func(context.Context, time.Duration) error
}

var netTransport = func() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableCompression = true
	return t
}()

func (h NetHTTP) Do(ctx context.Context, req HTTPRequest) (HTTPResponse, error) {
	sleep := h.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	return retries(ctx, req, sleep, func() (HTTPResponse, error, bool) { return h.once(ctx, req) })
}

func (h NetHTTP) once(ctx context.Context, req HTTPRequest) (HTTPResponse, error, bool) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	r, err := http.NewRequestWithContext(ctx, req.method(), req.URL, body)
	if err != nil {
		return HTTPResponse{}, fmt.Errorf("%s %s: %w", req.method(), req.URL, err), false
	}
	r.Header.Set("User-Agent", "abox/"+buildinfo.Version)
	for k, v := range req.Header {
		r.Header.Set(k, v)
	}
	if !req.Bearer.IsEmpty() {
		r.Header.Set("Authorization", "Bearer "+string(req.Bearer.Reveal()))
	}
	transport := h.Transport
	if transport == nil {
		transport = netTransport
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		// a request with a key never follows one: Go keeps Authorization on a same-host redirect, whatever the port
		if !req.Follow || !req.Bearer.IsEmpty() {
			return http.ErrUseLastResponse
		}
		if len(via) >= 10 {
			return errors.New("more than 10 redirects")
		}
		if via[0].URL.Scheme == "https" && next.URL.Scheme != "https" {
			return fmt.Errorf("refusing a redirect from https to %s", next.URL.Scheme)
		}
		return nil
	}}
	resp, err := client.Do(r)
	if err != nil {
		var dns *net.DNSError
		return HTTPResponse{}, noAnswer(req, err), timedOut(err) || errors.As(err, &dns)
	}
	defer resp.Body.Close()
	out := HTTPResponse{Code: resp.StatusCode}
	switch {
	case req.ToFile != "" && out.OK():
		err = writeBody(req.ToFile, resp.Body, req.maxBody())
	case !out.OK():
		// cut, never refused: the answer is the status, the body only its explanation
		out.Body, err = io.ReadAll(io.LimitReader(resp.Body, min(req.maxBody(), failedBodyMax)))
	default:
		out.Body, err = readBody(resp.Body, req.maxBody())
	}
	if err != nil {
		return HTTPResponse{}, noAnswer(req, err), timedOut(err)
	}
	if retryable(out.Code) {
		if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs > 0 {
			out.retryAfter = min(time.Duration(secs)*time.Second, retryAfterMax)
		}
	}
	return out, nil, retryable(out.Code)
}

func noAnswer(req HTTPRequest, err error) error {
	if ue := (*url.Error)(nil); errors.As(err, &ue) {
		err = ue.Err // it repeats the method and the URL
	}
	if timedOut(err) {
		return fmt.Errorf("%s %s: no answer in time", req.method(), req.URL)
	}
	return fmt.Errorf("%s %s: %w", req.method(), req.URL, err)
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

var errTooLarge = errors.New("the answer is larger than the bound")

func readBody(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

func writeBody(path string, r io.Reader, limit int64) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = errTooLarge
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// StubHTTP is the test network (`abox-test-http METHOD URL`, body on stdin); never given a key (--bearer flags it).
type StubHTTP struct{ Runner Runner }

const StubHTTPProgram = "abox-test-http"

func StubArgs(req HTTPRequest) []string {
	args := []string{req.method(), req.URL}
	if req.Timeout > 0 {
		args = append(args, "--max-time", strconv.FormatInt(int64((req.Timeout+time.Second-1)/time.Second), 10))
	}
	if !req.Bearer.IsEmpty() {
		args = append(args, "--bearer")
	}
	if req.Follow {
		args = append(args, "--follow")
	}
	if req.Retries > 0 {
		args = append(args, "--retry", strconv.Itoa(req.Retries))
	}
	return args
}

func (s StubHTTP) Do(ctx context.Context, req HTTPRequest) (HTTPResponse, error) {
	c := Cmd{Name: StubHTTPProgram, Args: StubArgs(req)}
	if req.Body != nil {
		c.Stdin = bytes.NewReader(req.Body)
	}
	res, err := s.Runner.Run(ctx, c)
	if err != nil {
		return HTTPResponse{}, fmt.Errorf("%s %s: %w", req.method(), req.URL, err)
	}
	if !res.OK() {
		return HTTPResponse{}, fmt.Errorf("%s %s: no answer (the test stub exited %d)", req.method(), req.URL, res.ExitCode)
	}
	head, rest, _ := bytes.Cut(res.Stdout, []byte("\n"))
	code, err := strconv.Atoi(strings.TrimSpace(string(head)))
	if err != nil {
		return HTTPResponse{}, fmt.Errorf("%s %s: the test stub printed no status code", req.method(), req.URL)
	}
	out := HTTPResponse{Code: code}
	if req.ToFile != "" && out.OK() {
		err = writeBody(req.ToFile, bytes.NewReader(rest), req.maxBody())
	} else {
		out.Body, err = readBody(bytes.NewReader(rest), req.maxBody())
	}
	if err != nil {
		return HTTPResponse{}, fmt.Errorf("%s %s: %w", req.method(), req.URL, err)
	}
	return out, nil
}

func (s Session) StopHTTPAfter(stop context.Context) HTTP {
	h := s.HTTP
	if h == nil {
		h = noHTTP{}
	}
	return HTTPStopAfter{HTTP: h, Stop: stop}
}

// HTTPStopAfter is StopAfter for requests: no request starts once Stop is done, and one in flight is abandoned.
type HTTPStopAfter struct {
	HTTP
	Stop context.Context
}

func (h HTTPStopAfter) Do(ctx context.Context, req HTTPRequest) (HTTPResponse, error) {
	if h.Stop.Err() != nil {
		return HTTPResponse{}, ErrInterrupted
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(h.Stop, cancel)()
	res, err := h.HTTP.Do(ctx, req)
	if h.Stop.Err() != nil && (err != nil || !res.OK()) {
		return HTTPResponse{}, fmt.Errorf("%w: %v %s: no answer before the signal", ErrInterrupted, req.method(), req.URL)
	}
	return res, err
}

// AskHealth: GET URL/health on a loopback URL within timeout, 2xx-3xx (redirects never followed); else why not.
func AskHealth(ctx context.Context, web HTTP, url string, timeout time.Duration) (bool, string) {
	res, err := web.Do(ctx, HTTPRequest{URL: url + "/health", Timeout: timeout})
	switch {
	case err != nil:
		return false, "no answer"
	case res.Code < 200 || res.Code >= 400:
		return false, fmt.Sprintf("HTTP %d", res.Code)
	}
	return true, ""
}
