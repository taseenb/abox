package apply

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A Box with RecordProbes keeps each live credential's last probe in StateDir/probes.json (root 0600, atomic). A
// staged replacement's probe is recorded only once committed.

const probesLimit = 1 << 20

func ProbesPath(p box.Paths) string { return filepath.Join(p.StateDir, box.ProbesFile) }

func ReadProbes(files sys.FS, p box.Paths) box.ProbeRecords {
	data, err := files.ReadFileLimit(ProbesPath(p), probesLimit)
	if err != nil {
		return box.ParseProbeRecords(nil)
	}
	return box.ParseProbeRecords(data)
}

func (b *Box) LastProbe(name string) (box.ProbeRecord, bool) {
	r, ok := ReadProbes(b.S.FS, b.P).Probes[name]
	return r, ok
}

func probeKind(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func recorded(kind string) bool {
	switch kind {
	case "llm":
		return true
	}
	return false
}

func (b *Box) probeLines(out io.Writer, name, file string, setenv []string, args ...string) (bool, string) {
	var lines bytes.Buffer
	ok := b.probeOnly(io.MultiWriter(out, &lines), name, file, setenv, args...)
	return ok, lines.String()
}

func (b *Box) keepProbe(name string, ok bool, lines string, args []string) {
	if !b.RecordProbes || !recorded(probeKind(args)) {
		return
	}
	b.SetProbe(name, box.ReadProbeLines(probeKind(args), ok, lines, b.probeTime()))
}

func (b *Box) probeTime() string {
	now := time.Now
	if b.S.Now != nil {
		now = b.S.Now
	}
	return now().UTC().Format(time.RFC3339)
}

// HostProbe records the repo host's credential as auth test and the doctor read it on its socket: health's login (and
// an app's slug for its bot), the checks' verdict (a fail row fails it), the first fail's (else warning's) words as
// note, the expiry from a row named "... expiry", and the repositories the doctor asked about.
func HostProbe(at time.Time, h sys.HostHealth, rows []sys.HostCheck, repos []box.ProbeRepo) box.ProbeRecord {
	ok := true
	note, warned := "", ""
	r := box.ProbeRecord{At: at.UTC().Format(time.RFC3339), Login: h.Login, Repos: repos}
	sort.Slice(r.Repos, func(i, j int) bool { return r.Repos[i].Slug < r.Repos[j].Slug })
	if slug, bot := strings.CutSuffix(h.Login, "[bot]"); bot {
		r.App = slug // an app's bot acts for it
	}
	for _, c := range rows {
		switch c.Level {
		case "fail":
			if ok {
				note = c.Name + ": " + c.Text
			}
			ok = false
		case "warn":
			if warned == "" {
				warned = c.Name + ": " + c.Text
			}
		}
		if strings.HasSuffix(c.Name, " expiry") {
			r.Expires, r.ExpiresInDays = expiryOf(c.Text, at)
		}
	}
	if note == "" {
		note = warned
	}
	r.OK, r.Note, r.Verdict = &ok, note, box.ProbeOK
	if !ok {
		r.Verdict = box.ProbeFailed
	}
	return r.Withheld()
}

// A probed repository's states besides ok: the host refuses it or sees none (ProbeNoAccess), or sees it but the box
// cannot push there (ProbeNoPush, from access' push verdict).
const (
	ProbeNoAccess = "no-access"
	ProbeNoPush   = "no-push"
)

// HostRepo maps the host's answer for slug to a state: ok when it exists, no-access when refused; false when the host
// did not answer for it (left out of the record). access (nil: the host did not answer; a host without the access read
// gives repo's can_push) is the push verdict: a repository it sees but the box cannot push to is no-push.
func HostRepo(slug string, st sys.RepoState, err error, access *sys.RepoAccess) (box.ProbeRepo, bool) {
	r := box.ProbeRepo{Slug: slug, State: box.ProbeOK}
	var e *sys.RepoHostError
	switch {
	case err == nil && st.Exists && access != nil && !access.Push.OK:
		r.State = ProbeNoPush
	case err == nil && st.Exists:
	case err == nil:
		r.State = ProbeNoAccess
	case !errors.As(err, &e) || e.Kind != "refused":
		return r, false
	default:
		r.State = ProbeNoAccess
	}
	return r, true
}

// Unreached: the repositories a record's probe found out of the box's reach (no-access or no-push), by lower-case slug.
func Unreached(r box.ProbeRecord) map[string]bool {
	out := map[string]bool{}
	for _, repo := range r.Repos {
		if repo.State == ProbeNoAccess || repo.State == ProbeNoPush {
			out[strings.ToLower(repo.Slug)] = true
		}
	}
	return out
}

// HostTitle: the repo host's name from its manifest (its "name"), else its id, else "the repo host".
func HostTitle(r ext.Reader, p box.Paths, provider string) string {
	if provider == "" {
		return "the repo host"
	}
	cat, _ := CatalogWithOutside(r, p.Tree, p)
	if m := cat[provider]; m != nil && m.Name != "" {
		return m.Name
	}
	return provider
}

// HostProbeFailed records a credential that the repo host refused, the error as its note.
func HostProbeFailed(at time.Time, err error) box.ProbeRecord {
	no := false
	return box.ProbeRecord{At: at.UTC().Format(time.RFC3339), OK: &no, Verdict: box.ProbeFailed, Note: sys.RepoHostWords(err)}.Withheld()
}

// expiryOf: the date in an expiry row's parentheses and the whole days left from at; none when no date parses.
func expiryOf(text string, at time.Time) (string, *int) {
	for rest := text; ; {
		_, after, ok := strings.Cut(rest, "(")
		date, next, closed := strings.Cut(after, ")")
		if !ok || !closed {
			return "", nil
		}
		for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05 -0700 MST", time.RFC3339} {
			if t, err := time.Parse(layout, date); err == nil {
				days := int((t.Unix() - at.Unix()) / 86400)
				return date, &days
			}
		}
		rest = next
	}
}

func (b *Box) SetProbe(name string, r box.ProbeRecord) {
	b.editProbes(func(records box.ProbeRecords) { records.Probes[name] = r })
}

func (b *Box) SetUntestable(name, note string) {
	if !b.RecordProbes {
		return
	}
	b.SetProbe(name, box.UntestableRecord(b.probeTime(), note))
}

func (b *Box) ForgetProbe(name string) {
	if !b.RecordProbes {
		return
	}
	if _, err := b.S.FS.Lstat(ProbesPath(b.P)); errors.Is(err, fs.ErrNotExist) {
		return
	}
	b.editProbes(func(records box.ProbeRecords) { delete(records.Probes, name) })
}

// editProbes edits probes.json under a lock file, so concurrent recorders both keep theirs.
func (b *Box) editProbes(edit func(box.ProbeRecords)) {
	if info, err := b.S.FS.Stat(b.P.StateDir); err != nil || !info.IsDir() {
		return // no box here yet (the state directory is the installer's)
	}
	path := ProbesPath(b.P)
	lock, err := sys.WaitLock(path + ".lock")
	if err != nil {
		b.Warn("could not keep the probe's record in %s: %v", path, err)
		return
	}
	defer lock.Release()
	records := ReadProbes(b.S.FS, b.P)
	edit(records)
	if err := b.WriteRoot(path, records.Format(), 0o600); err != nil {
		b.Warn("could not keep the probe's record in %s: %v", path, err)
	}
}
