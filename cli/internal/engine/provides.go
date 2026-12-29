package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The contracts the box's extensions provide: each a socket unit the converge renders and starts with the extension's
// units (a URL provider has none); a single contract has one provider per box, or the plan refuses.

// ContractRegistry is the release tree's first-party contracts folder; test builds point it elsewhere.
var ContractRegistry = ext.RegistryOf

func (e *Extensions) contracts() ext.ContractLookup {
	if e.lookup == nil {
		e.lookup = ext.KnownContracts(e.S.FS.ReadFile, ContractRegistry(e.P.Tree))
	}
	return e.lookup
}

// singleProviders: a second provider of a single contract, as one error.
func (e *Extensions) singleProviders(desired ext.Desired) error {
	if problems := ext.SingleProblems(e.Cat, sortedKeys(desired), e.contracts()); len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// askSocket is AskSocketHealth with the engine's dialer. Under the suites' stub network (ABOX_TEST=1) without a dialer,
// the stub answers (200 unless CURL_FAIL=1): their worlds serve no socket and must not wait out a health timeout.
func (e *Extensions) askSocket(sock string) (bool, string) {
	if e.Dial == nil && e.S.Stubbed() {
		res, err := e.S.Web().Do(e.Ctx, sys.HTTPRequest{URL: "unix:" + sock + ":/health", Timeout: HealthAsk})
		switch {
		case err != nil:
			return false, "no answer"
		case !res.OK():
			return false, healthWhy(res.Code, res.Body)
		}
		return true, ""
	}
	return AskSocketHealth(e.Ctx, e.Dial, sock)
}

// NotConfigured begins the why of a provider serving without its credential yet: health answers 401 {error, kind:
// "auth", hint?}. The apply's wait takes it as up and warns with the hint (else the error); the doctor still fails it.
const NotConfigured = "no working credential: "

// HostAway begins the why of a provider whose host does not answer, or limits it for now (health answers the kind
// "transient" or "rate"). The apply's wait goes on with a warning after awayAsks of them; the doctor still fails it.
const HostAway = "its host is not available: "

func healthWhy(code int, body []byte) string {
	switch e := sys.HealthFailure(code, body); {
	case e.Kind == "auth":
		return NotConfigured + sys.RepoHostWords(e)
	case e.HostAway():
		return HostAway + e.Text
	}
	return fmt.Sprintf("HTTP %d", code)
}

// AskSocketHealth GETs /health on the Unix socket sock, expecting 2xx-3xx; else "no answer" or the code. nil dial is
// the system's; each ask is bounded by HealthAsk.
func AskSocketHealth(ctx context.Context, dial func(ctx context.Context, network, addr string) (net.Conn, error), sock string) (bool, string) {
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	client := &http.Client{Timeout: HealthAsk, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "unix", sock) }}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://abox/health", nil)
	if err != nil {
		return false, err.Error()
	}
	res, err := client.Do(req)
	if err != nil {
		return false, "no answer"
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 200 && res.StatusCode < 400 {
		return true, ""
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return false, healthWhy(res.StatusCode, body)
}
