// Package ext is the model of abox's extensions: manifest, validation, options, dependency order, recorded state and
// plan. It is pure: it reads through a sys.FS-shaped reader and runs nothing; engine executes a plan.
package ext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/jsonx"
)

const ManifestFile = "extension.json"

const NoticeMax = 200

type Manifest struct {
	Schema string `json:"$schema,omitempty"`
	// Format: the manifest's format (absent: 1), read before the rest; Abox: the abox versions it is for.
	Format      FormatNumber `json:"format,omitempty"`
	ID          string       `json:"id" schema:"required"`
	Version     string       `json:"version" schema:"required"`
	Abox        AboxRange    `json:"abox,omitempty"`
	Name        string       `json:"name" schema:"required"`
	Description string       `json:"description" schema:"required"`
	// Icon: a PNG in the tree, exactly 256 × 256 pixels, at most 64 KiB (icon.go).
	Icon string `json:"icon" schema:"required"`
	// Notice: one line a run's cost line adds while installed (a cost abox cannot count).
	Notice      string                `json:"notice,omitempty"`
	Requires    []string              `json:"requires,omitempty"`
	Options     map[string]Option     `json:"options,omitempty"`
	Packages    *Packages             `json:"packages,omitempty"`
	Files       []File                `json:"files,omitempty"`
	Credentials map[string]Credential `json:"credentials,omitempty"`
	Models      map[string]Model      `json:"models,omitempty"`
	// Capabilities: what it may reach beyond its namespace (counted in its Risk).
	Capabilities *Capabilities      `json:"capabilities,omitempty"`
	Services     map[string]Service `json:"services,omitempty"`
	Provides     map[string]Provide `json:"provides,omitempty"`
	Consumes     map[string]Consume `json:"consumes,omitempty"` // the core's contracts its services read (consumes.go)
	Checks       []Probe            `json:"checks,omitempty"`
	Resources    *Needs             `json:"resources,omitempty"`
	Data         *Data              `json:"data,omitempty"`
	Agents       *Agents            `json:"agents,omitempty"`
	Repo         *Repo              `json:"repo,omitempty"`
	// Harness: what it gives each harness, by id; only the active harness's block is read.
	Harness map[string]*HarnessBlock `json:"harness,omitempty"`
	Web     *Web                     `json:"web,omitempty"`
	// Ops: its admin operations (ID.NAME), each run as the extension.
	Ops map[string]AdminOp `json:"ops,omitempty"`
	// Commands: its command word (abox WORD VERB), each verb one of its ops; Setup: its guided setup (commands.go).
	Commands *Commands `json:"commands,omitempty"`
	Setup    *Setup    `json:"setup,omitempty"`

	Dir    string  `json:"-"`
	Origin string  `json:"-"`
	Source *Source `json:"-"`
	// Compose: its Compose file (a recorded manifest's: from its journal); composeProblems, composeApart (NoNetwork), composeSteps: that file's.
	Compose                       string `json:"-"`
	composeProblems, composeSteps []string
	composeApart                  bool
	// Skills: its skills/NAME/SKILL.md names, sorted; nil for a recorded manifest.
	Skills []string `json:"-"`
	// Page: its web/ files, sorted; nil without one and when recorded. pageProblems: that folder's.
	Page         []string `json:"-"`
	pageProblems []string
	// PageScript: page.ts or page.js at the root, "" for web/.
	PageScript string `json:"-"`
	// Entry: main.ts or main.js at the root; "" without one and when recorded. entryProblems: that file's.
	Entry         string `json:"-"`
	entryProblems []string
	// Warnings: what loading it found that refuses nothing (a provider built for an older contract revision); validate,
	// add, update, the upgrade's check and the doctor show them.
	Warnings []string `json:"-"`
}

const (
	OriginAbox    = "abox"
	OriginOutside = "outside"
)

type Option struct {
	Type        string            `json:"type" schema:"required"`
	Enum        []any             `json:"enum,omitempty"`
	Default     any               `json:"default,omitempty"`
	Description string            `json:"description" schema:"required"`
	Format      string            `json:"format,omitempty"`
	Properties  map[string]Option `json:"properties,omitempty"`
	Required    []string          `json:"required,omitempty"`
}

type Packages struct {
	Apt        []string       `json:"apt,omitempty"`
	Npm        []NpmPackage   `json:"npm,omitempty"`
	Repository *AptRepository `json:"apt_repository,omitempty"`
	Conflicts  []Conflict     `json:"conflicts,omitempty"`
	// Units: units the packages ship, enabled and started after them.
	Units []string `json:"units,omitempty"`
}

// AptRepository: the source for the packages, written (key pinned by sha256) only when one is missing; root-equivalent
// (its packages' scripts run as root).
type AptRepository struct {
	URL        string   `json:"url" schema:"required"`
	Key        string   `json:"key" schema:"required"`
	KeySHA256  string   `json:"key_sha256" schema:"required"`
	Suite      string   `json:"suite" schema:"required"`
	Components []string `json:"components" schema:"required"`
	Distros    []string `json:"distros,omitempty"`
}

type Conflict struct {
	Package string `json:"package" schema:"required"`
	Why     string `json:"why" schema:"required"`
}

type File struct {
	Source string `json:"source,omitempty"`
	// Content: the file's text, a string or a JSON value (written indented).
	Content json.RawMessage   `json:"content,omitempty"`
	URL     map[string]string `json:"url,omitempty"`
	SHA256  map[string]string `json:"sha256,omitempty"`
	Target  string            `json:"target,omitempty"`
	Mode    string            `json:"mode,omitempty"`
	Render  bool              `json:"render,omitempty"`
}

// Credential: generated once by the engine ("hex32"), or Supplied: never generated, sealed by the admin (abox auth set
// NAME), the installer or a conversion; a service loads it only once sealed. UnlessData guards a generated one made for
// data (a database password): unsealed with data present, none is generated and the converge fails until it is
// supplied. KeepWithData and supplied credentials survive remove and go with purge: abox cannot remake them.
type Credential struct {
	Generate     string `json:"generate,omitempty"`
	Supplied     bool   `json:"supplied,omitempty"`
	UnlessData   string `json:"unless_data,omitempty"`
	KeepWithData bool   `json:"keep_with_data,omitempty"`
	// SetBy and When: credentialuse.go.
	SetBy string            `json:"set_by,omitempty"`
	When  map[string]string `json:"when,omitempty"`
}

// Kept: the credential survives ext remove (keep_with_data, or supplied).
func (c Credential) Kept() bool { return c.KeepWithData || c.Supplied }

// Needs: disk (GiB, beyond abox's) and memory (GiB, kept from the runs).
type Needs struct {
	DiskGiB int `json:"disk_gib,omitempty"`
	MemGiB  int `json:"mem_gib,omitempty"`
}

const NeedsMax = 64

func (m *Manifest) DiskGiB() int {
	if m == nil || m.Resources == nil {
		return 0
	}
	return m.Resources.DiskGiB
}

func (m *Manifest) MemGiB() int {
	if m == nil || m.Resources == nil {
		return 0
	}
	return m.Resources.MemGiB
}

type Seconds int

func (s *Seconds) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil // Parse refuses it (nullAt)
	}
	f, err := strconv.ParseFloat(string(b), 64)
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1e9 {
		return fmt.Errorf("a timeout must be a whole number of seconds, not %s", b)
	}
	*s = Seconds(f)
	return nil
}

type Data struct {
	Dirs []string `json:"dirs,omitempty"`
	// Owners: folders below /var/lib/ID or /var/backups/ID owned by a non-root uid (same gid): data folders made
	// UID:UID 0700 at each apply, the folder only; the levels above stay root's.
	Owners  map[string]int `json:"owners,omitempty"`
	Backup  Hook           `json:"backup,omitempty"`
	Restore Hook           `json:"restore,omitempty"`
	// Scheduled adds the data to the nightly backup.
	Scheduled bool `json:"scheduled,omitempty"`
}

// Executables: the files abox runs, relative to the folder: data hooks and in-folder service and check programs. Staged
// executable and read as hooks are.
func (m *Manifest) Executables() []string {
	var out []string
	if d := m.Data; d != nil {
		for _, h := range []Hook{d.Backup, d.Restore} {
			if !h.Entry() {
				out = append(out, string(h))
			}
		}
	}
	inTree := func(argv []string) {
		if len(argv) > 0 {
			if rel, ok := strings.CutPrefix(argv[0], "{{ext.dir}}/"); ok && !slices.Contains(out, rel) {
				out = append(out, rel)
			}
		}
	}
	names := make([]string, 0, len(m.Services))
	for name := range m.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		inTree(m.Services[name].Run)
		inTree(m.Services[name].Stop)
	}
	for _, c := range m.Checks {
		inTree(c.Command)
	}
	for _, name := range sortedKeys(m.Ops) {
		inTree(m.Ops[name].Run)
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

const (
	HookBackup  = "backup"
	HookRestore = "restore"
)

// HookPath: m's hook file for role (the entry for an export); "" without one.
func (m *Manifest) HookPath(role string) string {
	if h := m.hook(role); !h.Entry() {
		return string(h)
	}
	return m.Entry
}

// DataDirs: data.dirs then owned folders not listed, in path order.
func (m *Manifest) DataDirs() []string {
	if m == nil || m.Data == nil {
		return nil
	}
	out := slices.Clone(m.Data.Dirs)
	for _, d := range slices.Sorted(maps.Keys(m.Data.Owners)) {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// DataOwner: the uid owning data folder dir; ok false for a root folder.
func (m *Manifest) DataOwner(dir string) (uid int, ok bool) {
	if m.Data == nil {
		return 0, false
	}
	uid, ok = m.Data.Owners[dir]
	return uid, ok
}

func (m *Manifest) RootDataDirs() []string {
	return slices.DeleteFunc(m.DataDirs(), func(d string) bool { return strings.HasPrefix(d, "~/") })
}

func (m *Manifest) belowRootData(p string) bool {
	if path.Clean(p) != p || !path.IsAbs(p) {
		return false
	}
	return slices.ContainsFunc(m.RootDataDirs(), func(root string) bool { return p == root || strings.HasPrefix(p, root+"/") })
}

type Agents struct {
	Path []string          `json:"path,omitempty"`
	Env  map[string]string `json:"env,omitempty"`
	Dirs []string          `json:"dirs,omitempty"`
	// Subids: the agents get subordinate ids (rootless containers) when they have none.
	Subids bool `json:"subids,omitempty"`
	// Person: false keeps Path, Env and Dirs from the person's account (ForPerson); absent is true.
	Person *bool `json:"person,omitempty"`
	// MCPServers: stdio MCP servers of the tree for the agents (agents.go)
	MCPServers map[string]AgentsMCP `json:"mcp_servers,omitempty"`
}

type Repo struct {
	Prepare []string `json:"prepare,omitempty"`
}

func IsID(id string) bool { return idPattern.MatchString(id) }

// IsCredentialName: lowercase letters, digits and _, a letter first.
func IsCredentialName(name string) bool { return credPattern.MatchString(name) }

var (
	idPattern      = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	// a Debian package name, never ending in "-" (apt-get reads that as a removal)
	packagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*[a-z0-9+.]$`)
	credPattern    = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)
	noticePattern  = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,` + strconv.Itoa(NoticeMax) + `}$`)
	envPattern     = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	optionPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	sha256Pattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// a contract's name in {{provides.K}} has digits, @, / and -
	placeholderRe = regexp.MustCompile(`\{\{\s*([a-z_.]+|provides\.[a-z0-9@/._-]+)\s*\}\}`)
)

var Arches = []string{"amd64", "arm64"}

// Parse decodes a manifest strictly; a refusal lists every problem, one a line. A format this release does not read is
// a *FormatError, read before the decode: the manifest's only problem.
func Parse(data []byte, dir string) (*Manifest, error) {
	file := path.Join(dir, ManifestFile)
	if err := formatProblem(peek(data).format, MinFormat, MaxFormat, releaseVersion()); err != nil {
		return nil, err
	}
	var m Manifest
	if problems := decodeProblems(data, file, reflect.TypeOf(m)); problems != nil {
		return nil, errors.New(strings.Join(problems, "\n"))
	}
	if err := jsonx.Strict(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "json: "))
	}
	m.Dir = dir
	m.placeTool()
	return &m, nil
}

// placeTool: the extension's tool (its first download with no target and mode) goes to /opt/abox/tools/ID/PINS/ID,
// 0755, first on the agents' PATH. PINS is the first 12 hex of the sha256 of its pins (ARCH SHA256 lines): a new
// version is a new folder, the same on every box.
func (m *Manifest) placeTool() {
	for i, f := range m.Files {
		if f.Target != "" || f.Mode != "" || len(f.URL) == 0 {
			continue
		}
		h := sha256.New()
		for _, arch := range Arches {
			fmt.Fprintf(h, "%s %s\n", arch, f.SHA256[arch])
		}
		dir := path.Join(Folders(m.ID)[1], hex.EncodeToString(h.Sum(nil))[:12])
		m.Files[i].Target, m.Files[i].Mode = path.Join(dir, m.ID), "0755"
		if m.Agents == nil {
			m.Agents = &Agents{}
		}
		m.Agents.Path = append([]string{dir}, m.Agents.Path...)
		return
	}
}

type Payload func(rel string) bool

func (m *Manifest) Check(folder string, has Payload) []string {
	var p problems
	p.prefix = m.ID
	if m.ID == "" {
		p.prefix = folder
	}
	switch {
	case !idPattern.MatchString(m.ID):
		p.add("id %q must be lowercase letters, digits and dashes (2-32, a letter first)", m.ID)
	case m.ID != folder:
		p.add("id %q differs from its folder %q", m.ID, folder)
	default:
		checkID(&p, m.ID)
	}
	if !versionPattern.MatchString(m.Version) {
		p.add("version %q is not MAJOR.MINOR.PATCH", m.Version)
	}
	if strings.TrimSpace(m.Name) == "" {
		p.add("name is empty")
	}
	if strings.TrimSpace(m.Description) == "" {
		p.add("description is empty")
	}
	if m.Notice != "" && !noticePattern.MatchString(m.Notice) {
		p.add("notice must be one line of at most %d characters", NoticeMax)
	}
	for _, r := range m.Requires {
		if !idPattern.MatchString(r) || r == m.ID {
			p.add("requires %q is not another extension's id", r)
		}
	}
	checkOptions(&p, "options", m.Options)
	m.checkPackages(&p)
	targets := map[string]bool{}
	for i, f := range m.Files {
		m.checkFile(&p, fmt.Sprintf("files[%d]", i), f, has)
		if f.Target != "" && targets[f.Target] {
			p.add("files[%d]: target %s is given twice", i, f.Target)
		}
		targets[f.Target] = true
	}
	m.checkCredentials(&p)
	m.checkModels(&p)
	if r := m.Resources; r != nil {
		for _, k := range []struct {
			key string
			n   int
		}{{"disk_gib", r.DiskGiB}, {"mem_gib", r.MemGiB}} {
			if k.n < 0 || k.n > NeedsMax {
				p.add("resources.%s must be 0-%d (GiB)", k.key, NeedsMax)
			}
		}
	}
	m.checkServices(&p, has)
	m.checkContracts(&p)
	m.checkConsumes(&p)
	m.checkHarnessProfile(&p, has)
	m.checkCapabilities(&p)
	m.checkProbes(&p, has)
	m.checkData(&p, has)
	m.checkAgents(&p, has)
	m.checkMCPNames(&p)
	if r := m.Repo; r != nil {
		for _, c := range r.Prepare {
			if strings.TrimSpace(c) == "" || strings.ContainsAny(c, "\n\r\x00") {
				p.add("repo.prepare: %q is not one command line", c)
			}
		}
	}
	m.checkSkillFolders(&p, has)
	m.checkHarness(&p, has)
	m.checkPage(&p)
	for _, line := range m.entryProblems {
		p.add("%s", line)
	}
	m.checkOps(&p, has)
	m.checkCommands(&p)
	return p.list
}

func (m *Manifest) checkFile(p *problems, at string, f File, has Payload) {
	download := len(f.URL) > 0 || len(f.SHA256) > 0
	given := 0
	for _, g := range []bool{download, f.Source != "", f.Content != nil} {
		if g {
			given++
		}
	}
	switch {
	case given > 1:
		p.add("%s: give one of content, source and url", at)
	case f.Content != nil:
		if _, err := InlineContent(f.Content); err != nil {
			p.add("%s.content: %v", at, err)
		}
	case download:
		for _, arch := range Arches {
			if !strings.HasPrefix(f.URL[arch], "https://") {
				p.add("%s: url.%s must be an https URL", at, arch)
			}
			if !sha256Pattern.MatchString(f.SHA256[arch]) {
				p.add("%s: sha256.%s must be 64 lowercase hex digits", at, arch)
			}
		}
		if len(f.URL) != len(Arches) || len(f.SHA256) != len(Arches) {
			p.add("%s: url and sha256 name exactly %s", at, strings.Join(Arches, " and "))
		}
		if f.Render {
			p.add("%s: a download is not rendered", at)
		}
		if strings.HasPrefix(f.Target, "~/") {
			// the agents may run a download, never replace it (the engine writes it as root)
			p.add("%s: a download belongs to root, so %q must be under a root directory", at, f.Target)
		}
	case f.Source == "":
		p.add("%s: give content, source or url", at)
	default:
		m.checkPayload(p, at, f.Source, has)
	}
	switch {
	case download && f.Target == "" && f.Mode != "":
		p.add("%s: a download with no target is the extension's tool, placed with mode 0755. Leave mode out, or give a target", at)
		return
	case download && f.Target == "":
		p.add("%s: a second download has no target. Only one download can go without a target, so give this one a target", at)
		return
	}
	if err := placed(m.ID, f.Target, true); err != nil {
		p.add("%s.target: %v", at, err)
	}
	if mode, err := ParseMode(f.Mode); err != nil {
		p.add("%s: %v", at, err)
	} else if mode&0o002 != 0 {
		p.add("%s: mode %s lets anyone write the file", at, f.Mode)
	}
}

func (m *Manifest) checkPayload(p *problems, at, rel string, has Payload) {
	if !cleanRelative(rel) {
		p.add("%s: %q must be a path inside the extension's folder", at, rel)
		return
	}
	if !has(rel) {
		p.add("%s: %s %s", at, rel, missingWords(rel))
	}
}

func ParseMode(s string) (fs.FileMode, error) {
	if len(s) != 4 || s[0] != '0' {
		return 0, fmt.Errorf("mode %q must be four octal digits, 0 first (0644)", s)
	}
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return 0, fmt.Errorf("mode %q must be four octal digits, 0 first (0644)", s)
	}
	return fs.FileMode(n), nil
}

type Target struct {
	Root string
	Rel  string
}

// Roots: abox's configuration and tree, and the agents' home, which an extension's own paths must not reach.
var Roots = []string{"/etc/abox", "/opt/abox", "~"}

// CheckTarget reads a file's target: below one of Roots, a clean path.
func CheckTarget(t string) (Target, error) {
	if t == "" {
		return Target{}, fmt.Errorf("target is empty")
	}
	if strings.HasPrefix(t, "~/") {
		rel := strings.TrimPrefix(t, "~/")
		if !cleanRelative(rel) {
			return Target{}, fmt.Errorf("target %q is not a clean path", t)
		}
		return Target{"~", rel}, nil
	}
	if path.Clean(t) != t || !path.IsAbs(t) {
		return Target{}, fmt.Errorf("target %q is not a clean absolute path", t)
	}
	for _, root := range Roots {
		if root == "~" || !strings.HasPrefix(t, root+"/") {
			continue
		}
		return Target{root, strings.TrimPrefix(t, root+"/")}, nil
	}
	return Target{}, fmt.Errorf("target %q is outside /etc/abox, /opt/abox and the agents' home (~/)", t)
}

var dataRoots = []string{"/var/lib", "/var/backups"}

// The uids a data folder may be given: not root, nobody (65534) or chown's -1.
const (
	OwnerUIDMin = 1
	OwnerUIDMax = 65533
)

// checkOwners: each owned folder strictly below /var/lib/ID or /var/backups/ID, clean, outside an own service's state
// folder, with nothing owned or data below it, and a uid in range.
func (m *Manifest) checkOwners(p *problems) {
	roots := []string{"/var/lib/" + m.ID + "/", "/var/backups/" + m.ID + "/"}
	state := m.StateDir()
	for _, dir := range slices.Sorted(maps.Keys(m.Data.Owners)) {
		uid := m.Data.Owners[dir]
		switch {
		case path.Clean(dir) != dir || !path.IsAbs(dir):
			p.add("data.owners: %q is not a clean absolute path", dir)
		case !slices.ContainsFunc(roots, func(root string) bool { return strings.HasPrefix(dir, root) }):
			p.add("data.owners: %q must be below /var/lib/%s or /var/backups/%s", dir, m.ID, m.ID)
		case state != "" && strings.HasPrefix(dir, state+"/"):
			p.add("data.owners: %q is in %s, the state folder of the extension's own services (systemd gives it their account)", dir, state)
		case !plainPath.MatchString(dir):
			p.add("data.owners: %q is not a plain path (letters, digits, '.', '_', '-' and '/')", dir)
		}
		if uid < OwnerUIDMin || uid > OwnerUIDMax {
			p.add("data.owners: %q: uid %d must be %d-%d (never root's 0 nor nobody's 65534)", dir, uid, OwnerUIDMin, OwnerUIDMax)
		}
		for _, other := range m.DataDirs() {
			if strings.HasPrefix(other, dir+"/") {
				p.add("data.owners: %q is below the owned %q, which is its owner's", other, dir)
			}
		}
	}
}

func checkDataDir(d string) error {
	if rel, ok := strings.CutPrefix(d, "~/"); ok {
		if !cleanRelative(rel) || !plainPath.MatchString(rel) { // the hooks' sandbox takes a list joined with spaces
			return fmt.Errorf("%q is not a clean, plain path (letters, digits, '.', '_', '-' and '/')", d)
		}
		return nil
	}
	if path.Clean(d) != d || !path.IsAbs(d) {
		return fmt.Errorf("%q is not a clean absolute path", d)
	}
	if privateDataPattern.MatchString(d) {
		// every extension's own state folder is there (systemd's, root's 0700): its hooks would reach the others'
		return fmt.Errorf("%q is in systemd's /var/lib/private, which holds the state folders of the extensions' own services. "+
			"Declare /var/lib/ID instead. The extension's own service gets that folder as its state folder", d)
	}
	for _, root := range dataRoots {
		if strings.HasPrefix(d, root+"/") {
			return nil
		}
	}
	return fmt.Errorf("%q must be below /var/lib/ or /var/backups/, or in the agents' home (~/)", d)
}

func cleanRelative(rel string) bool {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || rel == "." {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "." || part == "" {
			return false
		}
	}
	return true
}

func checkPlaceholders(value string, options map[string]Option) error {
	for _, m := range placeholderRe.FindAllStringSubmatch(value, -1) {
		name := m[1]
		switch {
		case name == "agents.home" || name == "agents.uid":
		case strings.HasPrefix(name, "options."):
			if _, ok := lookupOption(options, strings.TrimPrefix(name, "options.")); !ok {
				return fmt.Errorf("{{%s}} names no option", name)
			}
		default:
			return fmt.Errorf("{{%s}} is not a known placeholder", name)
		}
	}
	return nil
}

func lookupOption(options map[string]Option, dotted string) (Option, bool) {
	parts := strings.Split(dotted, ".")
	cur := options
	for i, part := range parts {
		o, ok := cur[part]
		if !ok {
			return Option{}, false
		}
		if i == len(parts)-1 {
			return o, o.Type != "object"
		}
		if o.Type != "object" {
			return Option{}, false
		}
		cur = o.Properties
	}
	return Option{}, false
}

func checkOptions(p *problems, at string, options map[string]Option) {
	for _, name := range sortedKeys(options) {
		o := options[name]
		where := at + "." + name
		if !optionPattern.MatchString(name) {
			p.add("%s: %q is not an option name", at, name)
		}
		if strings.TrimSpace(o.Description) == "" {
			p.add("%s: the description is empty", where)
		}
		switch o.Type {
		case "string", "boolean", "number":
			for _, k := range []struct {
				key   string
				given bool
			}{{"properties", len(o.Properties) > 0}, {"required", len(o.Required) > 0}} {
				if k.given {
					p.add("%s: %s is for an object option only (this one is a %s)", where, k.key, o.Type)
				}
			}
			if f, ok := Formats[o.Format]; o.Format != "" && (!ok || f.Type != o.Type) {
				p.add("%s: format %q is not a %s format (%s)", where, o.Format, o.Type, strings.Join(formatNames(o.Type), ", "))
			}
		case "object":
			if len(o.Enum) > 0 {
				p.add("%s: an object has no enum", where)
			}
			if o.Default != nil {
				p.add("%s: an object's default comes from its properties", where)
			}
			if o.Format != "" {
				p.add("%s: an object has no format", where)
			}
			for _, r := range o.Required {
				if _, ok := o.Properties[r]; !ok {
					p.add("%s: required %q is not one of its properties", where, r)
				}
			}
			checkOptions(p, where, o.Properties)
			continue
		default:
			p.add("%s: type %q must be string, boolean, number or object", where, o.Type)
			continue
		}
		for _, v := range o.Enum {
			if err := checkScalar(o.Type, v); err != nil {
				p.add("%s: enum: %v", where, err)
			}
		}
		if o.Default != nil {
			if err := checkValue(o, o.Default); err != nil {
				p.add("%s: default: %v", where, err)
			}
		}
	}
}

type problems struct {
	prefix string
	list   []string
}

func (p *problems) add(format string, args ...any) {
	p.list = append(p.list, fmt.Sprintf("extension %s: ", p.prefix)+fmt.Sprintf(format, args...))
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
