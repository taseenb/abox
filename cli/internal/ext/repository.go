package ext

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// An extension's apt repository: root-equivalent (the box installs packages from it), so consent ranks it RiskRoot. The
// engine writes its key, checked against the pinned sha256, and its source line when a package is missing. URL, key URL
// and suite take {{os.id}} and {{os.codename}}.

var (
	repoURLPattern   = regexp.MustCompile(`^https://`)
	repoWordPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9.+_-]*$`)
	osPlaceholders   = []string{"os.id", "os.codename"}
	distroIDPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	osPlaceholderRe  = regexp.MustCompile(`\{\{\s*(os\.[a-z]+)\s*\}\}`)
	repoSuitePattern = regexp.MustCompile(`^([a-z0-9][a-z0-9.+_/-]*|\{\{os\.codename\}\})$`)
)

func checkRepository(p *problems, r *AptRepository) {
	at := "packages.apt_repository"
	for _, f := range []struct{ key, value string }{{"url", r.URL}, {"key", r.Key}} {
		if !repoURLPattern.MatchString(f.value) || strings.ContainsAny(f.value, " \t\n\"'") {
			p.add("%s.%s must be an https URL", at, f.key)
		}
		if err := checkOSPlaceholders(f.value); err != nil {
			p.add("%s.%s: %v", at, f.key, err)
		}
	}
	if !sha256Pattern.MatchString(r.KeySHA256) {
		p.add("%s.key_sha256 must be 64 lowercase hex digits", at)
	}
	if !repoSuitePattern.MatchString(r.Suite) {
		p.add("%s.suite %q is not a suite (stable, bookworm, {{os.codename}})", at, r.Suite)
	}
	if len(r.Components) == 0 {
		p.add("%s.components is empty", at)
	}
	for _, c := range r.Components {
		if !repoWordPattern.MatchString(c) {
			p.add("%s.components: %q is not a component (main, stable)", at, c)
		}
	}
	for _, d := range r.Distros {
		if !distroIDPattern.MatchString(d) {
			p.add("%s.distros: %q is not an os-release ID (ubuntu, debian)", at, d)
		}
	}
}

func checkOSPlaceholders(value string) error {
	for _, m := range placeholderRe.FindAllStringSubmatch(value, -1) {
		if !slices.Contains(osPlaceholders, m[1]) {
			return fmt.Errorf("{{%s}}: only {{os.id}} and {{os.codename}} fill a repository", m[1])
		}
	}
	return nil
}

type OSRelease struct{ ID, Codename string }

type RepoSource struct {
	URL, Key, KeySHA256, Suite string
	Components                 []string
}

// Line: deb [arch=… signed-by=…] URL SUITE COMPONENTS.
func (s RepoSource) Line(arch, keyring string) string {
	return fmt.Sprintf("deb [arch=%s signed-by=%s] %s %s %s\n", arch, keyring, s.URL, s.Suite, strings.Join(s.Components, " "))
}

// Resolve fills the repository for this box, or says why it has none for it.
func (r *AptRepository) Resolve(os OSRelease) (RepoSource, error) {
	if len(r.Distros) > 0 && !slices.Contains(r.Distros, os.ID) {
		return RepoSource{}, fmt.Errorf("the apt repository %s has packages for %s, not for this box's %q", r.URL,
			strings.Join(r.Distros, " and "), os.ID)
	}
	var missing string
	fill := func(text string) string {
		return osPlaceholderRe.ReplaceAllStringFunc(text, func(m string) string {
			name := osPlaceholderRe.FindStringSubmatch(m)[1]
			v := map[string]string{"os.id": os.ID, "os.codename": os.Codename}[name]
			if v == "" && missing == "" {
				missing = name
			}
			return v
		})
	}
	s := RepoSource{URL: fill(r.URL), Key: fill(r.Key), KeySHA256: r.KeySHA256, Suite: fill(r.Suite), Components: r.Components}
	if missing != "" {
		return RepoSource{}, fmt.Errorf("the apt repository %s needs {{%s}}, which this box's /etc/os-release does not give", r.URL, missing)
	}
	if !repoWordPattern.MatchString(s.Suite) && !strings.Contains(s.Suite, "/") {
		return RepoSource{}, fmt.Errorf("the apt repository %s: the suite %q is not one", r.URL, s.Suite)
	}
	return s, nil
}

// Keyring and SourceList: where the repository goes. A key URL ending in .gpg is a binary keyring (id.gpg), else
// armored (id.asc).
func Keyring(dir, id, key string) string {
	if strings.HasSuffix(key, ".gpg") {
		return dir + "/" + id + ".gpg"
	}
	return dir + "/" + id + ".asc"
}

func SourceList(dir, id string) string { return dir + "/" + id + ".list" }
