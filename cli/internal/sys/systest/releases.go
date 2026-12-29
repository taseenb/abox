package systest

import (
	"context"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/sys"
)

// FakeReleases is Releases from a script: the files it serves by URL, and where Latest's URLs redirect.
type FakeReleases struct {
	Files     map[string][]byte
	Redirects map[string]string // Latest: URL -> where it redirects
	Fetched   []string
}

func (f *FakeReleases) Fetch(_ context.Context, rawURL string, max int64, w io.Writer) error {
	f.Fetched = append(f.Fetched, rawURL)
	data, ok := f.Files[rawURL]
	if !ok {
		return fmt.Errorf("%s answered %w", rawURL, sys.ErrReleaseNotFound)
	}
	if int64(len(data)) > max {
		return fmt.Errorf("%s is more than %d bytes", rawURL, max)
	}
	_, err := w.Write(data)
	return err
}

func (f *FakeReleases) Latest(_ context.Context, rawURL string) (string, error) {
	f.Fetched = append(f.Fetched, rawURL)
	to, ok := f.Redirects[rawURL]
	if !ok {
		return "", fmt.Errorf("%s did not redirect (it answered %w)", rawURL, sys.ErrReleaseNotFound)
	}
	return to, nil
}
