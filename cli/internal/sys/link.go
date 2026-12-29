package sys

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/taseenb/abox/cli/internal/secret"
)

func OpenerFor(goos string, getenv func(string) string) string {
	if name := getenv("ABOX_OPEN"); name != "" {
		return name
	}
	if goos == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// OpenLink is the one place a secret is in an argument list (`open`/`xdg-open` take a URL): the login link is one-use
// and lives five minutes, so the instant in the process list is the accepted exposure. No error names the link.
func OpenLink(ctx context.Context, r Runner, opener, base string, token secret.Secret, extra string) error {
	return OpenURL(ctx, r, opener, base+"#grant="+string(token.Reveal())+extra)
}

// OpenURL opens url in the browser with opener (OpenerFor); no error from here names the URL.
func OpenURL(ctx context.Context, r Runner, opener, url string) error {
	res, err := r.Run(ctx, Cmd{Name: opener, Args: []string{url}, Timeout: TimeoutOpener})
	if err != nil {
		return fmt.Errorf("could not run %s", opener)
	}
	if !res.OK() {
		return fmt.Errorf("%s did not open the link (exit %d)", opener, res.ExitCode)
	}
	return nil
}

func PrintLink(w io.Writer, base string, token secret.Secret, extra string) error {
	_, err := fmt.Fprintf(w, "%s#grant=%s%s\n", base, token.Reveal(), extra)
	return err
}

func RedirectToLink(w http.ResponseWriter, base string, token secret.Secret, extra string) {
	w.Header().Del("Content-Type")
	w.Header().Set("Location", base+"#grant="+string(token.Reveal())+extra)
	w.WriteHeader(http.StatusSeeOther)
}
