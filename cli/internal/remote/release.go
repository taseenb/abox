package remote

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Releases: a tree and its SHA256SUMS under one tag; a checksum proves the published file, not who published it.
const releaseBase = "https://github.com/taseenb/abox/releases/download"

const (
	maxSumsBytes        = 1 << 20
	maxReleaseTreeBytes = 128 << 20
)

func TreeAsset(version string) string { return "abox-" + version + "-tree.tar.gz" }

// DocsAsset is the release's built docs site, unpacked into DocsDir below bin/abox's prefix for `abox docs`.
func DocsAsset(version string) string { return "abox-" + version + "-docs.tar.gz" }

const DocsDir = "share/abox/docs"

// DocsDirOf is DocsDir for the binary at exe (PREFIX/bin/abox).
func DocsDirOf(exe string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(exe)), filepath.FromSlash(DocsDir))
}

// ReleaseVersion strips a leading v. Only a version ever reaches a URL.
func ReleaseVersion(in string) (string, error) {
	v := strings.TrimPrefix(in, "v")
	if !versionPattern.MatchString(v) {
		return "", fmt.Errorf("%q is not a release version (like 0.44.0)", in)
	}
	return v, nil
}

func Older(a, b string) bool {
	pa, oka := versionParts(a)
	pb, okb := versionParts(b)
	if !oka || !okb {
		return false
	}
	for i := 0; i < 3; i++ {
		if pa.num[i] != pb.num[i] {
			return pa.num[i] < pb.num[i]
		}
	}
	return pa.pre != "" && (pb.pre == "" || pa.pre < pb.pre)
}

type versionOf struct {
	num [3]int
	pre string
}

func versionParts(v string) (versionOf, bool) {
	v = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "abox "), "v")
	if !versionPattern.MatchString(v) {
		return versionOf{}, false
	}
	var out versionOf
	core, pre, _ := strings.Cut(v, "-")
	out.pre = pre
	for i, part := range strings.SplitN(core, ".", 3) {
		n, err := strconv.Atoi(part)
		if err != nil {
			return versionOf{}, false
		}
		out.num[i] = n
	}
	return out, true
}

// releaseBaseOf is GitHub, or a local directory server when ABOX_RELEASE_BASE says so; nothing else may be named.
func releaseBaseOf(getenv func(string) string) (string, error) {
	raw := getenv("ABOX_RELEASE_BASE")
	if raw == "" {
		return releaseBase, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || !sys.IsLoopbackHost(u.Hostname()) {
		return "", errors.New("ABOX_RELEASE_BASE may only name a directory served on this machine (http://127.0.0.1:PORT), to try a release before it is published. For anything else, download the release yourself and use --source")
	}
	return strings.TrimRight(raw, "/"), nil
}

var sumHash = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func checksumOf(sums []byte, name string) (string, bool) {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(strings.TrimRight(line, "\r"))
		if len(fields) != 2 || !sumHash.MatchString(fields[0]) {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), true
		}
	}
	return "", false
}

var assetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// FetchAsset refuses a file SHA256SUMS does not list before the download, then compares its SHA-256.
func FetchAsset(ctx context.Context, s sys.Session, version, name string, max int64) ([]byte, error) {
	version, err := ReleaseVersion(version)
	if err != nil {
		return nil, err
	}
	if !assetName.MatchString(name) || strings.Contains(name, "..") {
		return nil, fmt.Errorf("%q is not the name of a release file", name)
	}
	root, sums, err := fetchSums(ctx, s, version)
	if err != nil {
		return nil, err
	}
	return fetchListed(ctx, s, version, root, sums, name, max)
}

func fetchSums(ctx context.Context, s sys.Session, version string) (root string, sums []byte, err error) {
	if s.Releases == nil {
		return "", nil, errors.New("this build cannot download releases")
	}
	base, err := releaseBaseOf(s.Getenv)
	if err != nil {
		return "", nil, err
	}
	root = base + "/v" + version + "/"
	var buf bytes.Buffer
	if err := s.Releases.Fetch(ctx, root+"SHA256SUMS", maxSumsBytes, &buf); err != nil {
		return "", nil, fmt.Errorf("release v%s: %w", version, err)
	}
	return root, buf.Bytes(), nil
}

func fetchListed(ctx context.Context, s sys.Session, version, root string, sums []byte, name string, max int64) ([]byte, error) {
	want, ok := checksumOf(sums, name)
	if !ok {
		return nil, fmt.Errorf("the SHA256SUMS file of release v%s does not list %s, so the file cannot be verified", version, name)
	}
	var data bytes.Buffer
	hash := sha256.New()
	if err := s.Releases.Fetch(ctx, root+name, max, io.MultiWriter(&data, hash)); err != nil {
		return nil, fmt.Errorf("release v%s: %w", version, err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return nil, fmt.Errorf("release v%s: %s does not match SHA256SUMS (expected %s, got %s), so abox did not use it", version, name, want[:12], got[:12])
	}
	return data.Bytes(), nil
}

// FetchRelease checks the tree's shape and the binary for arch against SHA256SUMS.
func FetchRelease(ctx context.Context, s sys.Session, version string, arch Arch) (Tree, error) {
	version, err := ReleaseVersion(version)
	if err != nil {
		return Tree{}, err
	}
	root, sums, err := fetchSums(ctx, s, version)
	if err != nil {
		return Tree{}, err
	}
	data, err := fetchListed(ctx, s, version, root, sums, TreeAsset(version), maxReleaseTreeBytes)
	if err != nil {
		return Tree{}, err
	}
	files, size, binaries, err := inspectTree(data, version)
	if err != nil {
		return Tree{}, fmt.Errorf("release v%s: %w", version, err)
	}
	tree := Tree{Version: version, Data: data, Files: files, Bytes: size, Label: "release v" + version}
	name := TreeBinary(version, arch)
	got, ok := binaries[name]
	if !ok {
		return Tree{}, fmt.Errorf("release v%s has no abox binary for a box of architecture %s (%s)", version, arch, name)
	}
	want, ok := checksumOf(sums, BoxBinary(version, arch))
	if !ok {
		return Tree{}, fmt.Errorf("the SHA256SUMS file of release v%s does not list %s, so the binary in its tree cannot be verified", version, BoxBinary(version, arch))
	}
	if got != want {
		return Tree{}, fmt.Errorf("release v%s: the binary in its tree does not match the release's %s in SHA256SUMS, so abox did not use it", version, BoxBinary(version, arch))
	}
	tree.Binary = name + " (the release's own)"
	return tree, nil
}

const releaseLatest = "https://github.com/taseenb/abox/releases/latest"

var tagPath = regexp.MustCompile(`/tag/(v[^/?#]+)$`)

func LatestRelease(ctx context.Context, s sys.Session) (string, error) {
	if s.Releases == nil {
		return "", errors.New("this build cannot look up releases")
	}
	base, err := releaseBaseOf(s.Getenv)
	if err != nil {
		return "", err
	}
	latest := releaseLatest
	if base != releaseBase {
		root, ok := strings.CutSuffix(base, "/download")
		if !ok {
			return "", errors.New("ABOX_RELEASE_BASE must end in /download so that abox can find the newest release. Otherwise, name the version to install")
		}
		latest = root + "/latest"
	}
	to, err := s.Releases.Latest(ctx, latest)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(to)
	if err != nil {
		return "", fmt.Errorf("the newest release's address is not a valid URL: %q", to)
	}
	m := tagPath.FindStringSubmatch(u.Path)
	if m == nil {
		return "", fmt.Errorf("%s did not lead to a release page", latest)
	}
	return ReleaseVersion(m[1])
}

// inspectTree refuses what must never reach root's installer: an absolute or escaping path, non-plain files, a tree
// lacking the installer's files, a wrong VERSION.
func inspectTree(data []byte, version string) (int, int64, map[string]string, error) {
	var files int
	var size int64
	binaries := map[string]string{}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return 0, 0, nil, errors.New("the download is not a gzip file")
	}
	tr := tar.NewReader(zr)
	seen := map[string]bool{}
	first := true
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			if first {
				return 0, 0, nil, errors.New("the download is not a tar archive")
			}
			return 0, 0, nil, fmt.Errorf("the tar is damaged: %w", err)
		}
		first = false
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue // `git archive` starts every tar with one (the commit id): metadata, not a file
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "" || name != path.Clean(name) || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "\x00") {
			return 0, 0, nil, fmt.Errorf("an unusual path in the tree: %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
		default:
			return 0, 0, nil, fmt.Errorf("an entry that is not a plain file or directory: %s", name)
		}
		if files++; files > maxTreeEntries {
			return 0, 0, nil, fmt.Errorf("more than %d files", maxTreeEntries)
		}
		if size += h.Size; size > maxTreeBytes {
			return 0, 0, nil, fmt.Errorf("more than %d bytes of content", maxTreeBytes)
		}
		seen[name] = true
		if strings.HasPrefix(name, "dist/") {
			hash := sha256.New()
			if _, err := io.Copy(hash, io.LimitReader(tr, maxBinaryBytes+1)); err != nil {
				return 0, 0, nil, fmt.Errorf("the tar is damaged: %w", err)
			}
			binaries[name] = hex.EncodeToString(hash.Sum(nil))
		}
		if name == "VERSION" {
			body, _ := io.ReadAll(io.LimitReader(tr, 64))
			if got := strings.TrimSpace(string(body)); got != version {
				return 0, 0, nil, fmt.Errorf("the tree's VERSION file holds %s, not %s", got, version)
			}
		}
	}
	for _, need := range requiredInTree {
		if !seen[need] {
			return 0, 0, nil, fmt.Errorf("the tree has no %s. It must be flat, with lib/install.sh at its root", need)
		}
	}
	return files, size, binaries, nil
}
