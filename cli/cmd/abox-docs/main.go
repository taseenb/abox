// Command abox-docs writes the site's generated reference (site/src/content/docs/reference/) from the packages abox
// runs, so a page cannot disagree with the code. A `go run` tool (the site's prebuild), never in a release binary.
//
//	go run ./cmd/abox-docs [-repo DIR] OUTDIR
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/taseenb/abox/cli/internal/sys"
)

func main() {
	repo := flag.String("repo", "..", "the repository's root (its extensions/ and contracts/)")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: abox-docs [-repo DIR] OUTDIR")
		os.Exit(2)
	}
	pages, err := generate(*repo)
	if err == nil {
		err = write(sys.OSFS{NoSync: true}, flag.Arg(0), pages)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "abox-docs:", err)
		os.Exit(1)
	}
}

func generate(repo string) (map[string]string, error) {
	pages := cliPages(registry())
	pages["manifest.md"] = manifestPage()
	cards, err := extensionPages(repo)
	if err != nil {
		return nil, err
	}
	for k, v := range cards {
		pages[k] = v
	}
	return pages, nil
}

// write replaces dir with pages: a page the code no longer makes does not linger.
func write(fsys sys.OSFS, dir string, pages map[string]string) error {
	if err := fsys.RemoveAll(dir); err != nil {
		return err
	}
	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := fsys.EnsureDir(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := fsys.WriteFile(path, []byte(pages[name]), 0o644); err != nil {
			return err
		}
	}
	return nil
}
