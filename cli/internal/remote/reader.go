package remote

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// ReleaseReader reads releases from GitHub or, on a 404 without ABOX_RELEASE_BASE, through gh signed in as you (a
// repository that needs a sign-in answers 404 too); the same SHA256SUMS checks apply, and once gh was needed the rest goes through gh.
type ReleaseReader struct {
	s sys.Session
	// the command the 404 message tells the person to run again ("": the same command)
	again string
	// OnBox is root on a box (`sudo abox update`): the 404's ways in are root's gh, the client's update and --source,
	// never a mirror on the box's loopback, which the agents' account shares.
	OnBox bool
	viaGH bool
}

const BoxSourceHint = "download the release's tree and SHA256SUMS on your own machine, from https://github.com/taseenb/abox/releases, and check it with " +
	"sha256sum -c SHA256SUMS --ignore-missing. Then copy its tree to the box, unpack it, and run sudo abox upgrade --source DIR"

func NewReleaseReader(s sys.Session, again string) *ReleaseReader {
	return &ReleaseReader{s: s, again: again}
}

func (r *ReleaseReader) get(ctx context.Context, fetch func(sys.Session) error) error {
	err := fetch(r.s)
	if r.viaGH || !errors.Is(err, sys.ErrReleaseNotFound) || r.s.Getenv("ABOX_RELEASE_BASE") != "" {
		return err
	}
	gh := sys.GHReleases{Runner: r.s.Runner, FS: r.s.FS}
	if !gh.SignedIn(ctx) {
		again := r.again
		if again == "" {
			again = "the same command"
		}
		const why = "GitHub answers 404 when a release does not exist, and when its repository needs a sign-in. Check the version"
		if r.OnBox {
			return fmt.Errorf("%w: %s. For a repository that needs a sign-in, sign in root's gh on this machine with sudo gh auth login "+
				"(your own gh login is not root's), then run %s again. Or run abox update on your own machine: it reads the release there "+
				"and sends it to the box. Or %s", err, why, again, BoxSourceHint)
		}
		return fmt.Errorf("%w: %s. For a repository that needs a sign-in, run gh auth login, then run %s again. "+
			"Or serve the release on this machine (download/vX.Y.Z/ with SHA256SUMS and the release's files, "+
			"and latest redirecting to tag/vX.Y.Z) and run %s", err, why, again, withBase(again))
	}
	if r.s.Err != nil {
		fmt.Fprintln(r.s.Err, "GitHub answered 404 to a download without a sign-in. Reading the release through gh ...")
	}
	r.s.Releases, r.viaGH = gh, true
	return fetch(r.s)
}

// withBase is again with ABOX_RELEASE_BASE set for it: sudo drops the caller's environment.
func withBase(again string) string {
	const base = "ABOX_RELEASE_BASE=http://127.0.0.1:PORT/download "
	if rest, ok := strings.CutPrefix(again, "sudo "); ok {
		return "sudo " + base + rest
	}
	return base + again
}

func (r *ReleaseReader) Latest(ctx context.Context) (string, error) {
	var v string
	err := r.get(ctx, func(s sys.Session) (err error) {
		v, err = LatestRelease(ctx, s)
		return err
	})
	return v, err
}

func (r *ReleaseReader) Asset(ctx context.Context, version, name string, max int64) ([]byte, error) {
	var data []byte
	err := r.get(ctx, func(s sys.Session) (err error) {
		data, err = FetchAsset(ctx, s, version, name, max)
		return err
	})
	return data, err
}

func (r *ReleaseReader) Tree(ctx context.Context, version string, arch Arch) (Tree, error) {
	var tree Tree
	err := r.get(ctx, func(s sys.Session) (err error) {
		tree, err = FetchRelease(ctx, s, version, arch)
		return err
	})
	return tree, err
}

type UpgradeTo struct {
	Version     string
	Reader      *ReleaseReader
	DryRun, Yes bool
}
