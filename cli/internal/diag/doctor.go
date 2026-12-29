package diag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The doctor's check framework: one line per check, a summary, and the same object as JSON.

type Check struct {
	Status string `json:"status"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	// Harness: the harness the row is about ("" the box's own; abox harness status keeps a harness's rows)
	Harness string `json:"harness,omitempty"`
}

const (
	StatusOK   = "ok"
	StatusWarn = "warn"
	StatusPlan = "plan"
	StatusFail = "fail"
)

// Note is a line printed between checks, not a check; --json does not show it.
type Note struct {
	After int
	Text  string
}

type Checkup struct {
	Checks []Check
	Notes  []Note
}

func (c Checkup) Counts() (ok, warn, plan, fail int) {
	for _, ch := range c.Checks {
		switch ch.Status {
		case StatusOK:
			ok++
		case StatusWarn:
			warn++
		case StatusPlan:
			plan++
		case StatusFail:
			fail++
		}
	}
	return ok, warn, plan, fail
}

func (c Checkup) Failed() bool {
	_, _, _, fail := c.Counts()
	return fail > 0
}

func (c Checkup) Summary(w io.Writer) {
	ok, warn, plan, fail := c.Counts()
	_, _ = fmt.Fprintf(w, "\ndoctor: %d ok, %d planned, %d warning(s), %d failure(s)\n", ok, plan, warn, fail)
}

func writeCheck(w io.Writer, ch Check) {
	mark := ""
	switch ch.Status {
	case StatusOK:
		mark = "[ok]  "
	case StatusWarn:
		mark = "[warn]"
	case StatusPlan:
		mark = "[plan]"
	case StatusFail:
		mark = "[fail]"
	}
	detail := ""
	if ch.Detail != "" {
		detail = " — " + ch.Detail
	}
	_, _ = fmt.Fprintf(w, "  %s %s%s\n", mark, ch.Name, detail)
}

// DoctorReport is `abox doctor --json`.
type DoctorReport struct {
	OK     int     `json:"ok"`
	Warn   int     `json:"warn"`
	Plan   int     `json:"plan"`
	Fail   int     `json:"fail"`
	Checks []Check `json:"checks"`
}

func (c Checkup) Report() DoctorReport { return c.object() }

func (c Checkup) object() DoctorReport {
	ok, warn, plan, fail := c.Counts()
	checks := c.Checks
	if checks == nil {
		checks = []Check{}
	}
	return DoctorReport{ok, warn, plan, fail, checks}
}

// JSON is pretty-printed; DEL and the C1 controls are escaped for a terminal after encoding.
func (c Checkup) JSON() []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // jq printed `<` and `>` as they are
	enc.SetIndent("", "  ")
	_ = enc.Encode(c.object())
	return render.EscapeJSON(out.Bytes())
}

type DoctorOptions struct {
	// Fix is --fix.
	Fix  bool
	JSON bool
	// AfterInstall: a code host credential not sealed yet, or a code host that does not answer, is a warning, not a failure.
	AfterInstall bool
	// AdminUser and AdminHome are the admin whose config is the box's source, "" when it cannot be resolved.
	AdminUser, AdminHome string
	ProbeProgram         string
	Live                 io.Writer
	// Cat, ReleaseSlot and ReleaseProjectSlot: nil asks the real ones; tests give their own.
	Cat                box.Catalog
	ReleaseSlot        func(repo string, slot int) error
	ReleaseProjectSlot func(project string, slot int) error
	// CommandCheck builds an extension's command check and what to do once it ran (the doctor does not reach the
	// engine); nil skips them.
	CommandCheck func(ctx context.Context, ab *apply.Box, cat ext.Catalog, m *ext.Manifest, n int, options map[string]any) (sys.Cmd, func(), error)
	// Dial reaches the contracts' Unix sockets; nil: the system's.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

type Doctor struct {
	ctx  context.Context
	s    sys.Session
	p    box.Paths
	root bool
	opt  DoctorOptions

	ab  *apply.Box
	cat box.Catalog

	report Checkup

	manifestRead bool
	manifest     manifestState
	deployedRead bool
	deployed     deployedState
	statusRead   bool
	status       statusState
	host         *repoHost
	// credRefused: the provider whose credential the code host refused, said once on that row
	credRefused string
	// hostAway: the code host does not answer, said once on its credential's row; awayFrom: its provider
	hostAway bool
	awayFrom string
	// about: the harness the rows said now are about (aboutHarness); harnesses: the installed ones, read once
	about         string
	harnesses     []string
	harnessesRead bool
	remoteRead    bool
	remote        string
	// helperState is what checkUnits learned of the workspace helper's socket; checkWorkspaceHelper reuses it.
	helperState *unitState
	adminState  *unitState
}

type unitState struct{ enabled, active bool }

type manifestState struct {
	exists bool
	read   bool // it decodes (box.ReadInstance)
	valid  bool
	in     box.Instance
	err    error // the strict read's
}

type deployedState struct {
	exists bool
	cfg    *box.Config
	ok     bool
}

func NewDoctor(ctx context.Context, s sys.Session, p box.Paths, root bool, opt DoctorOptions) *Doctor {
	getenv := s.Getenv
	s.Getenv = func(key string) string {
		switch key {
		case "ABOX_ADMIN_USER":
			return opt.AdminUser
		case "ABOX_ADMIN_HOME":
			return opt.AdminHome
		}
		return getenv(key)
	}
	d := &Doctor{ctx: ctx, s: s, p: p, root: root, opt: opt}
	d.ab = d.newBox(s.Err)
	if opt.Cat != nil {
		d.cat = opt.Cat
	} else {
		d.cat = d.ab.Cat
	}
	return d
}

func (d *Doctor) newBox(errOut io.Writer) *apply.Box {
	s := d.s
	s.Err = errOut
	b := apply.New(d.ctx, s, d.p, d.root)
	b.ProbeProgram = d.opt.ProbeProgram
	return b
}

func (d *Doctor) Run() Checkup {
	d.checkPlatform()
	d.checkInstance()
	d.checkInstanceDrift()
	d.checkAccount()
	d.checkAgentsAccount()
	d.checkDevAccount()
	d.checkWebAccount()
	d.checkManifest()
	d.checkTree()
	d.checkConfig()
	d.checkOutside()
	d.checkTelemetry()

	d.checkCredentials()
	d.checkHostPolicy()
	func() {
		defer d.aboutHarness(apply.ReadConfig(d.s.FS, d.p.ConfigDeployed).Harness)()
		d.checkHarnessFiles()
	}()
	d.checkOtherHarnesses()
	d.checkHarnessIsolation()
	d.checkSkillsStore()
	d.checkPrompts()
	d.checkRepos()
	d.checkProjects()
	d.checkPeople()
	d.checkVisibility()

	if d.phase2() {
		d.runPhase2()
		// the git gateway
		d.checkGateway()
		d.checkScratch()
		d.checkFirewall()
	}
	d.checkLogs()
	return d.report
}

func (d *Doctor) checkLogs() {
	if isDir(d.s.FS, d.p.LogDir) {
		d.ok("logs", fmt.Sprintf("%s (%d file(s))", d.p.LogDir, d.countLogs()))
	} else {
		d.warn("logs", d.p.LogDir+" missing")
	}
	if !d.phase2() {
		return
	}
	if isRegular(d.s.FS, d.p.Paused) {
		d.ok("standby", "the box is on standby ("+d.p.Paused+")")
	} else {
		d.ok("standby", "the box is not on standby")
	}
}

// countLogs: a directory reached through a link is not entered, and a path with a line feed counts twice.
func (d *Doctor) countLogs() int {
	dir := d.p.LogDir
	count := 0
	printed := func(path string) { count += 1 + strings.Count(path, "\n") }
	if strings.HasSuffix(filepath.Base(dir), ".log") {
		printed(dir)
	}
	if info, err := d.s.FS.Lstat(dir); err != nil || !info.IsDir() {
		return count
	}
	entries, _ := d.s.FS.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".log") {
			printed(dir + "/" + entry.Name())
		}
	}
	return count
}

func (d *Doctor) check(status, name, detail string) {
	// both fields are made terminal-safe, before the JSON too
	ch := Check{Status: status, Name: render.Safe(name), Detail: render.Safe(detail), Harness: d.about}
	if rest, ok := strings.CutPrefix(name, "extension "); ok && d.about == "" && slices.Contains(d.harnessIDs(), rest) {
		ch.Harness = rest // an extension's rows, when it is a harness
	}
	d.report.Checks = append(d.report.Checks, ch)
	if d.opt.Live != nil {
		writeCheck(d.opt.Live, ch)
	}
}

// aboutHarness: the rows said until the returned func runs are about harness id (Check.Harness).
func (d *Doctor) aboutHarness(id string) func() {
	before := d.about
	d.about = id
	return func() { d.about = before }
}

// harnessIDs: the harnesses the box holds, read once.
func (d *Doctor) harnessIDs() []string {
	if !d.harnessesRead {
		d.harnesses, d.harnessesRead = apply.HarnessesAt(d.s.FS, d.p), true
	}
	return d.harnesses
}

// said: a row of this name is in the report already (a later check that would say the same thing says nothing).
func (d *Doctor) said(name string) bool {
	return slices.ContainsFunc(d.report.Checks, func(c Check) bool { return c.Name == name })
}

func (d *Doctor) ok(name, detail string)   { d.check(StatusOK, name, detail) }
func (d *Doctor) warn(name, detail string) { d.check(StatusWarn, name, detail) }
func (d *Doctor) fail(name, detail string) { d.check(StatusFail, name, detail) }

func (d *Doctor) note(text string) {
	d.report.Notes = append(d.report.Notes, Note{After: len(d.report.Checks), Text: text})
	if d.opt.Live != nil {
		_, _ = io.WriteString(d.opt.Live, text)
	}
}

func (d *Doctor) manifestInfo() manifestState {
	if d.manifestRead {
		return d.manifest
	}
	d.manifestRead = true
	m := manifestState{}
	if info, err := d.s.FS.Stat(d.p.Instance); err == nil && info.Mode().IsRegular() {
		m.exists = true
		data, _ := d.s.FS.ReadFileLimit(d.p.Instance, readLimit)
		in, err := box.ReadInstance(data)
		if err == nil {
			m.in, m.read, m.valid = *in, true, in.Valid()
		}
		m.err = err
	}
	d.manifest = m
	return m
}

func (d *Doctor) deployedInfo() deployedState {
	if d.deployedRead {
		return d.deployed
	}
	d.deployedRead = true
	st := deployedState{}
	if info, err := d.s.FS.Stat(d.p.ConfigDeployed); err == nil && info.Mode().IsRegular() {
		st.exists = true
		data, _ := d.s.FS.ReadFileLimit(d.p.ConfigDeployed, readLimit)
		var doc any
		if doc, st.ok = parseDoc(data); st.ok {
			st.cfg = box.ConfigFrom(doc)
		}
	}
	d.deployed = st
	return st
}

func (d *Doctor) deployedConfig() *box.Config {
	if c := d.deployedInfo().cfg; c != nil {
		return c
	}
	return box.ConfigFrom(nil)
}

func (d *Doctor) harnessUnit() string { return apply.HarnessUnitAt(d.s.FS, d.p) }

func (d *Doctor) phase2() bool {
	return box.Phase2Present(d.p, func(path string) bool {
		_, err := d.s.FS.Stat(path)
		return err == nil
	})
}

// providerConfig is the deployed configuration, else the admin's, else the installer's seed.
func (d *Doctor) providerConfig() *box.Config {
	return d.ab.ProviderConfig()
}

func (d *Doctor) uname() string {
	res, err := d.s.Runner.Run(d.ctx, sys.Cmd{Name: "uname", Args: []string{"-m"}})
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(res.Stdout), "\r\n")
}

func firstLine(out []byte) string {
	s := string(out)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSuffix(s, "\r")
}

func (d *Doctor) runFirstLine(name string, args ...string) string {
	res, err := d.s.Runner.Run(d.ctx, sys.Cmd{Name: name, Args: args})
	if err != nil {
		return ""
	}
	return firstLine(res.Stdout)
}

func (d *Doctor) logGroup() string { return apply.LogGroup(d.ctx, d.s) }

func uniqueRefs(refs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	sort.Strings(out)
	return out
}

func parseDoc(data []byte) (any, bool) {
	if len(data) == 0 {
		return nil, false
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, false
	}
	return doc, true
}

func unixMode(m fs.FileMode) uint32 {
	bits := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return bits
}
