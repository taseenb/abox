package webcmd

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"runtime"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `abox web` with two boxes or more and none named: one page of all of them, which this command serves itself on its
// switch service. No box has a part in it. `/all/` is the page, and `/all/state` what is known of the boxes, for the
// token in the page's fragment. A press on a box is a link of the switch service. The rules and their reasons are in
// docs/security-web.md, "Several boxes".

const allPath = "all"

// tokenHeader has the page's token: a script of another origin cannot send it without this service's consent, which it
// never gives.
const tokenHeader = "X-Abox-Token"

// allPage is what web/boxes builds (scripts/build.sh). In a checkout without that build it holds a README only.
//
//go:embed allpage
var allPage embed.FS

var allTypes = map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2", ".svg": "image/svg+xml"}

const allPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; " +
	"form-action 'none'; frame-ancestors 'none'; base-uri 'none'"

// all: this is the command for all the boxes. What only one box can answer goes to the default one.
func (w *web) all(e *cli.Env, r *tunnelRequest) bool {
	if e.OnABox() || e.BoxNamed() || e.JSON || *r != (tunnelRequest{}) {
		return false
	}
	boxes, err := w.client.Boxes()
	return err == nil && len(boxes) > 1
}

func (w *web) runAll(ctx context.Context, e *cli.Env) (cli.Result, error) {
	w.assignPorts(ctx, e)
	raw := make([]byte, switchTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	g := w.newGlances(ctx, e)
	g.token = base64.RawURLEncoding.EncodeToString(raw)
	sw, err := w.startSwitch(ctx, e, "", remote.Ports{}, g)
	if err != nil {
		return nil, err
	}
	defer g.close()
	defer sw.Close()
	link, err := sw.startURL(fmt.Sprintf("http://127.0.0.1:%d/%s/", sw.port, allPath), secret.Secret{}, "read="+g.token+"&switch="+sw.token)
	if err != nil {
		return nil, err
	}
	opener := sys.OpenerFor(runtime.GOOS, e.Getenv)
	if res, err := e.Runner.Run(ctx, sys.Cmd{Name: opener, Args: []string{link}, Timeout: sys.TimeoutOpener}); err != nil || !res.OK() {
		e.Warnf("could not open a browser with %s. Open this link, which works once, for 5 minutes:", opener)
		fmt.Fprintln(e.Out, link)
	}
	fmt.Fprintln(e.Err, "the page of all your boxes is up (Ctrl-C ends it). For one box, run abox -b BOX web")
	<-ctx.Done()
	return cli.Say("the page of all your boxes is closed"), nil
}

// servesAll answers for the page. The caller checked the host.
func (s *switcher) servesAll(rw http.ResponseWriter, req *http.Request, name string) {
	h := rw.Header()
	h.Set("Content-Security-Policy", allPolicy)
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	own := req.Header.Get("Sec-Fetch-Site") == "same-origin" && req.Header.Get("Sec-Fetch-Mode") != "navigate"
	switch {
	case s.all == nil:
		plain(rw, http.StatusNotFound, "not found")
		return
	case name == "" && req.Header.Get("Sec-Fetch-Mode") == "navigate":
		name = "index.html"
	case !own:
		plain(rw, http.StatusForbidden, "only this service's own page")
		return
	}
	if name == "state" {
		if subtle.ConstantTimeCompare([]byte(req.Header.Get(tokenHeader)), []byte(s.all.token)) != 1 {
			plain(rw, http.StatusNotFound, "not found")
			return
		}
		body, err := json.Marshal(s.all.say(req.Context()))
		if err != nil {
			plain(rw, http.StatusInternalServerError, "no answer")
			return
		}
		h.Set("Content-Type", "application/json")
		_, _ = rw.Write(body)
		return
	}
	servesFile(rw, allPage, name)
}

func servesFile(rw http.ResponseWriter, page fs.FS, name string) {
	body, err := fs.ReadFile(page, "allpage/"+name)
	kind := allTypes[path.Ext(name)]
	if err != nil || kind == "" || strings.Contains(name, "/") {
		if name == "index.html" {
			plain(rw, http.StatusNotFound, "This abox was built without the page of all the boxes. Build it with scripts/build.sh, or open one box with abox -b BOX web")
			return
		}
		plain(rw, http.StatusNotFound, "not found")
		return
	}
	rw.Header().Set("Content-Type", kind)
	_, _ = rw.Write(body)
}
