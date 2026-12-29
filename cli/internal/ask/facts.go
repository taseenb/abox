package ask

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The box's facts, each from an allow-listed field read through its typed accessor (box.Config, the instance's
// extension records, the units' states, the credential store's names, doctor's last log): identifiers, states and
// numbers, never a value a field holds beside them (a provider's settings, an extension's options, a repository's
// commands, a credential). Nothing is written and no harness program runs (status's model notes may run the harness's
// catalog: they are left out).

// Each list is bounded: a box with more says how many it left out.
const (
	listMax      = 100
	doctorMax    = 40
	lineMax      = 240
	boxFactsMax  = 32 << 10
	doctorLogMax = 1 << 20
)

// boxFacts: the box as root reads it now, one fact a line.
func boxFacts(ctx context.Context, s sys.Session, p box.Paths) string {
	cfg := apply.ReadConfig(s.FS, p.ConfigDeployed)
	in, _ := box.LoadInstance(s.FS, p.Instance)
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	line("abox version: %s", word(buildinfo.Version))
	harness := apply.HarnessAt(s.FS, p)
	if harness == "" {
		line("harness: none")
	} else {
		line("harness: %s (how its runs sign in: %s)", word(harness), authWords(cfg, box.Keys{Has: (&sys.Credstore{FS: s.FS, Paths: p}).Has}))
	}

	line("models (a role without its own uses the default model):")
	model := func(slot, ref string) {
		switch {
		case ref == "" && slot == "default":
			line("  default: not set")
		case ref == "":
			line("  %s: the default model", slot)
		default:
			line("  %s: %s", slot, modelWord(ref))
		}
	}
	model("default", cfg.Models.Default)
	model("small", cfg.Models.Small)
	model("abox", cfg.Models.Abox)
	for _, role := range box.Roles {
		ref := ""
		for _, r := range cfg.Models.Roles {
			if r.ID == role {
				ref = r.Value
			}
		}
		model(role, ref)
	}

	if in == nil {
		line("extensions: unknown (the instance manifest cannot be read)")
	} else {
		line("extensions (id, version, state):")
		for _, e := range limited(extensionLines(in, harness), "extension(s)") {
			line("  %s", e)
		}
	}

	repos := []string{}
	for _, r := range cfg.Repos {
		switch {
		case !box.ValidRepoSlug(r.Slug) || !plain(r.Slug):
			repos = append(repos, "(an entry that is not owner/name)")
		case !r.Enabled():
			repos = append(repos, r.Slug+" (disabled)")
		default:
			repos = append(repos, r.Slug)
		}
	}
	if len(repos) == 0 {
		line("repositories: none")
	} else {
		line("repositories:")
		for _, r := range limited(repos, "repositories") {
			line("  %s", r)
		}
	}

	line("limits (an unset limit uses abox's default):")
	l := cfg.Limits
	for _, n := range []struct {
		key string
		v   box.Number
	}{{"max_fix_loops", l.MaxFixLoops}, {"max_cost_per_run_usd", l.MaxCostPerRunUSD}, {"max_cost_per_day_usd", l.MaxCostPerDayUSD},
		{"trail_retention_days", l.TrailRetentionDays}, {"trail_max_mb", l.TrailMaxMB}, {"max_builders_per_run", l.MaxBuildersPerRun},
		{"stall_min", l.StallMin}, {"max_run_min", l.MaxRunMin}, {"max_sessions", l.MaxSessions}} {
		line("  %s: %s", n.key, numberWord(n.v))
	}
	line("  stall_nudge: %t", l.StallNudge())
	switch n, ok := l.MaxParallelRuns.Override(); {
	case !ok:
		line("  max_parallel_runs: not a valid value")
	case n > 0:
		line("  max_parallel_runs: %d", n)
	default:
		line("  max_parallel_runs: auto")
	}

	agentd := "not installed"
	if units := unitStates(ctx, s, p); len(units) == 0 {
		line("units: none installed")
	} else {
		line("units:")
		for _, u := range units {
			line("  %s: %s", u[0], u[1])
			if u[0] == agentdUnit {
				agentd = u[1]
			}
		}
	}
	if _, err := s.FS.Stat(p.Paused); err == nil {
		agentd += ", on standby, so no new work starts. Run sudo abox standby off to end it"
	} else if agentd != "not installed" {
		agentd += ", not on standby"
	}
	line("agentd: %s", agentd)
	b.WriteString(doctorFacts(s, p))
	return bounded(b.String(), boxFactsMax)
}

// authWords: how the harness's runs sign in, as status says it: the default model's provider's sealed key (its
// subscription's: an API key), else the harness's own sign-in, else neither; with the providers' ids.
func authWords(cfg *box.Config, keys box.Keys) string {
	ref := cfg.Models.Default
	if ref == "" {
		return "no default model set"
	}
	id, _ := box.SplitModelRef(ref)
	if !box.ValidProviderID(id) {
		return "neither a sign-in nor a key, so no work starts"
	}
	switch {
	case keys.HasKey(id) && cfg.SignIn(id):
		return "an API key for its subscription provider (" + id + ")"
	case keys.HasKey(id):
		sealed := []string{id}
		for _, r := range append([]string{cfg.Models.Small, cfg.Models.Abox}, roleRefs(cfg)...) {
			if p, _ := box.SplitModelRef(r); r != "" && box.ValidProviderID(p) && keys.HasKey(p) && !slices.Contains(sealed, p) {
				sealed = append(sealed, p)
			}
		}
		return "the providers' sealed API keys (" + strings.Join(sealed, ", ") + ")"
	case cfg.SignIn(id):
		return "the harness's own sign-in (" + id + ")"
	}
	return "neither a sign-in nor a key, so no work starts (" + id + ")"
}

func roleRefs(cfg *box.Config) []string {
	var out []string
	for _, r := range cfg.Models.Roles {
		out = append(out, r.Value)
	}
	return out
}

// agentdUnit: the daemon's unit, among the units status shows.
const agentdUnit = "abox-agentd.service"

// unitStates: the units status shows (the harness's, agentd's, the web UI's) that are installed, each with its state.
func unitStates(ctx context.Context, s sys.Session, p box.Paths) [][2]string {
	var units []string
	for _, u := range []string{apply.HarnessUnitAt(s.FS, p), agentdUnit, "abox-web.service"} {
		if info, err := s.FS.Stat(filepath.Join(p.Systemd, u)); u != "" && err == nil && info.Mode().IsRegular() {
			units = append(units, u)
		}
	}
	var out [][2]string
	for i, st := range sys.UnitStates(ctx, s.Runner, units...) {
		state := word(st.Active)
		if state == "inactive" && apply.IdleOnUse(ctx, s.Runner, s.FS, p, units[i]) {
			state = apply.IdleWords // a harness's service at rest: its socket starts it
		}
		out = append(out, [2]string{word(units[i]), state})
	}
	return out
}

// extensionLines: each installed extension's id, version and state, the harness marked, sorted by id.
func extensionLines(in *box.Instance, harness string) []string {
	state, err := ext.StateOf(in)
	if err != nil || len(state) == 0 {
		return []string{"none"}
	}
	var out []string
	for id, inst := range state {
		if !ext.IsID(id) {
			continue
		}
		words := id + " " + word(inst.Version) + ", " + word(inst.Status)
		if inst.Origin != "" && inst.Origin != ext.OriginAbox {
			words += ", from outside abox"
		}
		if id == harness {
			words += " (the harness)"
		}
		out = append(out, words)
	}
	sort.Strings(out)
	return out
}

// doctorLog: the last doctor run's log, as `abox doctor` keeps it (latest-doctor.log links to it).
var doctorLog = regexp.MustCompile(`^doctor-(\d{8}T\d{6}Z)\.log$`)

// doctorFacts: the warnings and failures of the last doctor run's log, its time with them; none run: said so. The
// doctor is not run here: its checks reach the units, the network and the repository host, minutes on a slow box.
func doctorFacts(s sys.Session, p box.Paths) string {
	link := filepath.Join(p.LogDir, "latest-doctor.log")
	target, err := s.FS.Readlink(link)
	if err == nil && !filepath.IsAbs(target) {
		target = filepath.Join(p.LogDir, target)
	}
	m := doctorLog.FindStringSubmatch(filepath.Base(target))
	if err != nil || m == nil || filepath.Dir(target) != filepath.Clean(p.LogDir) {
		return "doctor: not run on this box yet. Run sudo abox doctor to check it\n"
	}
	if info, err := s.FS.Lstat(target); err != nil || !info.Mode().IsRegular() {
		return "doctor: not run on this box yet. Run sudo abox doctor to check it\n"
	}
	data, err := s.FS.ReadFileLimit(target, doctorLogMax)
	if err != nil {
		return "doctor: its last log cannot be read\n"
	}
	var lines []string
	for _, l := range bytes.Split(data, []byte("\n")) {
		text := strings.TrimSpace(string(l))
		for _, mark := range []string{"[warn]", "[fail]"} {
			if rest, ok := strings.CutPrefix(text, mark); ok {
				lines = append(lines, strings.Trim(mark, "[]")+": "+cut(mask.Text(strings.TrimSpace(rest)), lineMax))
			}
		}
	}
	at := m[1]
	when := at[0:4] + "-" + at[4:6] + "-" + at[6:8] + " " + at[9:11] + ":" + at[11:13] + " UTC"
	if len(lines) == 0 {
		return "doctor (last run " + when + "): no warning, no failure\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "doctor, last run %s. Run sudo abox doctor to check again. Its warnings and failures:\n", when)
	if len(lines) > doctorMax {
		lines = append(lines[:doctorMax], fmt.Sprintf("(%d more)", len(lines)-doctorMax))
	}
	for _, l := range lines {
		fmt.Fprintf(&b, "  %s\n", l)
	}
	return b.String()
}

// limited: the first listMax entries, then how many were left out.
func limited(list []string, what string) []string {
	if len(list) <= listMax {
		return list
	}
	return append(list[:listMax:listMax], fmt.Sprintf("(%d more %s)", len(list)-listMax, what))
}

// plain: s is one line the masker leaves as it is (no secret's shape).
func plain(s string) bool {
	return s != "" && !strings.ContainsAny(s, "\n\r") && mask.Text(s) == s
}

// word: s when it is a plain, short word; else a placeholder that holds none of it.
func word(s string) string {
	switch {
	case s == "":
		return "unknown"
	case len(s) > 128 || !plain(s) || strings.ContainsAny(s, " \t"):
		return "(not shown)"
	}
	return s
}

// modelWord: a model reference as written (provider/model#variant), else a placeholder.
func modelWord(ref string) string {
	if !box.ValidModelRef(ref) || !plain(ref) {
		return "(not a model reference)"
	}
	return ref
}

func numberWord(n box.Number) string {
	if n == "" {
		return "unset"
	}
	if _, ok := n.Float(); !ok {
		return "not a number"
	}
	return string(n)
}

// cut: at most n bytes of s, on a rune's boundary, marked when cut.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// bounded: at most n bytes of s, whole lines, marked when cut.
func bounded(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := strings.LastIndexByte(s[:n], '\n')
	if i < 0 {
		i = 0
	}
	return s[:i+1] + "(the rest left out: too long)\n"
}
