// Package docscmd holds `abox docs`: it serves the release's built docs read-only on 127.0.0.1 and opens the browser.
package docscmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry) {
	reg.Add(command())
}

type request struct {
	print bool
}

func command() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"docs"},
		Summary: "serve the documentation and open it in a browser",
		Long:    "Serves it on 127.0.0.1 until Ctrl-C.",
		Examples: []string{
			"abox docs --print",
		},
		Where:  cli.Anywhere,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.print, "print", false, "print the address, not open it")
	}, run)
}

func run(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
	if len(args) > 0 {
		return nil, flow.Usagef("docs takes no arguments, got %q", args[0])
	}
	if e.OnABox() {
		return nil, flow.Usagef("the documentation is served on the machine you run abox from. Run abox docs there")
	}
	dir, err := siteDir(e)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot open the docs site at %s: %w", dir, err)
	}
	defer root.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("cannot listen on 127.0.0.1: %w", err)
	}
	srv := &http.Server{Handler: Handler(root.FS()), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	url := "http://" + ln.Addr().String() + Base + "/"

	switch {
	case r.print || !e.InTTY:
		fmt.Fprintln(e.Out, url)
	default:
		answer, err := e.Prompt.Ask("Open the docs in your browser? [Y/n] ")
		if err == nil && flow.Yes(answer, true) {
			if oerr := sys.OpenURL(ctx, e.Runner, sys.OpenerFor(runtime.GOOS, e.Getenv), url); oerr != nil {
				e.Warnf("%v. Open %s in your browser", oerr, url)
			}
		} else {
			fmt.Fprintf(e.Err, "open %s in your browser\n", url)
		}
	}
	fmt.Fprintf(e.Err, "serving the docs on %s. Press Ctrl-C to stop\n", url)

	select {
	case <-ctx.Done():
	case err := <-served:
		return nil, fmt.Errorf("the docs server stopped: %w", err)
	}
	shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
	return cli.Say("docs server stopped"), nil
}

// siteDir finds PREFIX/share/abox/docs for PREFIX/bin/abox; a site without index.html is a missing one.
func siteDir(e *cli.Env) (string, error) {
	if e.Executable == nil {
		return "", errors.New("cannot find the path of this binary, so the docs site cannot be found")
	}
	exe, err := e.Executable()
	if err != nil {
		return "", fmt.Errorf("cannot find the path of this binary: %w", err)
	}
	dir := remote.DocsDirOf(exe)
	if _, err := e.FS.Stat(filepath.Join(dir, "index.html")); err != nil {
		return "", fmt.Errorf("the docs site is not installed (%s is missing). Run abox update to install it with the next release, or install-client.sh to install it with this one", filepath.Join(dir, "index.html"))
	}
	return dir, nil
}

func init() {
	// what Go's own table may lack on a minimal system (it reads /etc/mime.types where there is one)
	for ext, typ := range map[string]string{".woff2": "font/woff2", ".woff": "font/woff", ".txt": "text/plain; charset=utf-8",
		".xml": "application/xml", ".webmanifest": "application/manifest+json", ".svg": "image/svg+xml"} {
		_ = mime.AddExtensionType(ext, typ)
	}
}

// Base is the docs' folder on abox's site: the pages' links have it (site/src/base.mjs), so the docs are served there too.
const Base = "/docs"

// Handler serves site under Base, read-only (GET, HEAD, no listing); an os.Root FS, so nothing leaves the folder.
func Handler(site fs.FS) http.Handler {
	files := http.StripPrefix(Base, http.FileServerFS(noListing{site}))
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if req.URL.Path == "/" || req.URL.Path == Base { // "/" is the website's, which is not here
			http.Redirect(w, req, Base+"/", http.StatusFound)
			return
		}
		files.ServeHTTP(w, req)
	})
}

type noListing struct{ fs.FS }

func (n noListing) Open(name string) (fs.File, error) {
	f, err := n.FS.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.IsDir() {
		if _, err := fs.Stat(n.FS, path.Join(name, "index.html")); err != nil {
			f.Close()
			return nil, fs.ErrNotExist
		}
	}
	return f, nil
}
