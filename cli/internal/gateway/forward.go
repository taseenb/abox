package gateway

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	// replayMax: a request body up to this size is kept to send again after a renewed credential.
	replayMax = 1 << 20
	copyChunk = 32 << 10
)

// passUp and passDown: the headers carried to the remote and back; nothing else (no credential either way).
var (
	passUp   = []string{"Git-Protocol", "Content-Type", "Content-Encoding", "Accept", "User-Agent"}
	passDown = []string{"Content-Type", "Cache-Control", "Expires", "Pragma"}
)

// forward sends the request to the repository's remote with the host's credential for use, renews it once on the
// remote's 401, and streams the answer back; it answers the remote's status (0: none reached the caller from it).
func (s *Server) forward(w http.ResponseWriter, r *http.Request, slug, suffix, use string, body io.Reader) int {
	ctx := r.Context()
	remote, err := s.cfg.Host.RemoteURL(ctx, slug)
	if err != nil {
		s.hostFailed(w, r, slug, err)
		return 0
	}
	target := strings.TrimSuffix(remote, "/") + suffix
	var whole []byte
	var stream io.Reader
	if r.Method == http.MethodPost {
		prefix, err := io.ReadAll(io.LimitReader(body, replayMax+1))
		if err != nil {
			http.Error(w, "the request could not be read", http.StatusBadRequest)
			return 0
		}
		if len(prefix) <= replayMax {
			whole = prefix
		} else {
			stream = io.MultiReader(bytes.NewReader(prefix), body)
		}
	}
	for renew := false; ; renew = true {
		cred, err := s.cfg.Host.Credential(ctx, slug, use, renew)
		if err != nil {
			s.hostFailed(w, r, slug, err)
			return 0
		}
		var reqBody io.Reader
		switch {
		case whole != nil:
			reqBody = bytes.NewReader(whole)
		case stream != nil:
			reqBody = stream
		}
		up, err := http.NewRequestWithContext(ctx, r.Method, target, reqBody)
		if err != nil {
			http.Error(w, "the repository host's remote is not a URL", http.StatusBadGateway)
			return 0
		}
		for _, h := range passUp {
			if v := r.Header.Values(h); len(v) > 0 {
				up.Header[h] = v
			}
		}
		if whole != nil {
			up.ContentLength = int64(len(whole))
		} else if stream != nil && r.ContentLength > 0 {
			up.ContentLength = r.ContentLength
		}
		up.SetBasicAuth(cred.Username, cred.Password)
		res, err := s.client.Do(up)
		if err != nil {
			s.logf("%s: the repository host's remote did not answer: %s", slug, causeOf(err))
			title, _ := s.names(r.Context())
			http.Error(w, "abox: "+sentence(title)+" did not answer the gateway. "+fromHome, http.StatusBadGateway)
			return 0
		}
		if res.StatusCode == http.StatusUnauthorized && !renew && stream == nil {
			_ = res.Body.Close()
			continue
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized {
			s.logf("%s: the repository host's remote refused its credential (%s)", slug, use)
			s.credentialRefused(w, r)
			return 0
		}
		if res.StatusCode >= 500 {
			s.logf("%s: the repository host's remote answered %d", slug, res.StatusCode)
		}
		for _, h := range passDown {
			if v := res.Header.Values(h); len(v) > 0 {
				w.Header()[h] = v
			}
		}
		w.WriteHeader(res.StatusCode)
		rc := http.NewResponseController(w)
		buf := make([]byte, copyChunk)
		for {
			n, err := res.Body.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return res.StatusCode
				}
				_ = rc.Flush()
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					s.logf("%s: the repository host's answer broke off: %s", slug, causeOf(err))
				}
				return res.StatusCode
			}
		}
	}
}

// credentialRefused answers 502 with the line git shows as remote: (text/plain, which git prints on a failed
// info/refs): the host refused the box's credential, and the fix.
func (s *Server) credentialRefused(w http.ResponseWriter, r *http.Request) {
	title, _ := s.names(r.Context())
	http.Error(w, "abox: "+sentence(title)+" refused the box's credential. "+fromHome, http.StatusBadGateway)
}

// fromHome is the fix the person's account can follow: it cannot run sudo (S1's credential line's form).
const fromHome = "From your computer, run abox doctor to see why."

// hostFailed answers 502 with the line git shows as remote: (never a credential: the host's errors hold none): a
// refused credential's line, else the host's hint, else its words or (no answer) its failure, and the doctor.
func (s *Server) hostFailed(w http.ResponseWriter, r *http.Request, slug string, err error) {
	var e *sys.RepoHostError
	switch {
	case errors.As(err, &e) && e.Kind == "auth":
		s.logf("%s: the repository host refused its own credential. %s", slug, err)
		s.credentialRefused(w, r)
	case errors.As(err, &e) && e.Hint != "":
		s.logf("%s: the repository host failed. %s", slug, err)
		http.Error(w, "abox: "+e.Hint, http.StatusBadGateway)
	case errors.As(err, &e):
		s.logf("%s: the repository host failed. %s", slug, err)
		http.Error(w, "abox: "+strings.TrimSuffix(e.Error(), ".")+". "+fromHome, http.StatusBadGateway)
	default: // it did not answer as a host (no socket, a broken answer): the journal has the cause
		s.logf("%s: the repository host failed. %s", slug, err)
		http.Error(w, "abox: the box's repo host failed. "+fromHome, http.StatusBadGateway)
	}
}

// notServed is the refusal of a repository the box does not configure; its caller is the person's account.
func notServed(slug string) string {
	return slug + " is not one of the box's repositories. From your computer, run abox repos add " + slug + "."
}

// causeOf: err without the URL a *url.Error names.
func causeOf(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err.Error()
	}
	return err.Error()
}
