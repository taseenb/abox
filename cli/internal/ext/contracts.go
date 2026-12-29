package ext

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract"
)

// The contracts an extension provides (extensions provide and the core consumes; a core contract, run-state@1, is the
// reverse: the core provides it and an extension consumes it, consumes.go):
//
//	"provides":  { "trigger@1": { "service": "events" } },
//	"provides":  { "memory@1": { "service": "hindsight", "url": "http://127.0.0.1:{{options.ports.api}}" } },
//
// A contract (NAME@MAJOR) is the release registry's. URL contracts (memory@1) are served on the loopback by what a
// oneshot starts outside the sandbox; every other is a socket systemd holds for a long-running provider.

// RevisionMax: the highest revision a manifest may name.
const RevisionMax = 999

// RevisionOf: the revision of contract k the provider is built for (provides.K.revision; no key: 1).
func (p Provide) RevisionOf() int {
	if p.Revision == nil {
		return 1
	}
	return *p.Revision
}

// Provide: a contract the extension serves from one of its system services.
type Provide struct {
	Service string `json:"service" schema:"required"`
	// URL: a URL contract's endpoint, http://127.0.0.1:PORT (PORT a number or {{options.NAME}}); required for one,
	// refused otherwise.
	URL string `json:"url,omitempty"`
	// Revision: the contract's revision the provider is built for (contract.json's revision), 1 to RevisionMax; no
	// key is 1. Read offline and compared with the registry's at load (revision.go: older warned, newer refused).
	Revision *int `json:"revision,omitempty"`
	// The harness's profile, agent-harness@1's only (a trusted extension's). ReservedHome: agents' home paths the
	// harness keeps (~/REL; no extension declares in them); EnvPrefixes: prefixes it reads (no agents.env or provider
	// variable may use one; a repo-host@1 provider may declare it too: its credential's variables, which no provider,
	// repository value or run may carry, added to the core's fixed names and never overlapping them); SkillsLink: where the skills store is linked for it; Subscription: the provider whose own
	// sign-in it can run on (key and sign-in are one at a time: a sealed key wins); Auth:
	// the sign-in argvs; Alias: `abox WORD VERB`; Admin: the admin's own tree of its files; Session: how the person's
	// session runs it (session.go).
	ReservedHome []string      `json:"reserved_home,omitempty"`
	EnvPrefixes  []string      `json:"env_prefixes,omitempty"`
	SkillsLink   string        `json:"skills_link,omitempty"`
	Subscription *Subscription `json:"subscription,omitempty"`
	Auth         *Auth         `json:"auth,omitempty"`
	Alias        string        `json:"alias,omitempty"`
	Admin        *Admin        `json:"admin,omitempty"`
	Session      *Session      `json:"session,omitempty"`
}

// Admin: the admin's harness files, kept in ~/.abox/DIR and deployed to /etc/abox/DIR-admin. Kinds: each kind and its
// value: file extensions (pieces KINDs/NAME<ext>, the first ext the skeleton's) or a single root file's name. A
// skeleton is skeletons/KIND<first ext> or skeletons/FILE. The harness's render checks the tree and answers what only
// it knows (AdminAnswer).
type Admin struct {
	Dir   string            `json:"dir" schema:"required"`
	Kinds map[string]string `json:"kinds" schema:"required"`
}

// adminKindPattern, adminKindValue: a kind's word and value (one to four extensions, or a file name).
var (
	adminKindPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	adminKindValue   = regexp.MustCompile(`^(\.[a-z0-9]{1,8}( \.[a-z0-9]{1,8}){0,3}|[a-z0-9][a-z0-9_-]{0,54}\.[a-z0-9]{1,8})$`)
)

// File: the single file a kind is ("" for pieces).
func (a *Admin) File(kind string) string {
	if strings.HasPrefix(a.Kinds[kind], ".") {
		return ""
	}
	return a.Kinds[kind]
}

// Exts: a kind's file extensions, the skeleton's first.
func (a *Admin) Exts(kind string) []string {
	if a.File(kind) != "" {
		return nil
	}
	return strings.Fields(a.Kinds[kind])
}

// Skeleton: a kind's skeleton, relative to the extension's folder.
func (a *Admin) Skeleton(kind string) string {
	if f := a.File(kind); f != "" {
		return "skeletons/" + f
	}
	return "skeletons/" + kind + a.Exts(kind)[0]
}

// Piece: the kind and name of tree file rel; ok false for no piece.
func (a *Admin) Piece(rel string) (kind, name string, ok bool) {
	for k := range a.Kinds {
		if f := a.File(k); f != "" && rel == f {
			return k, f, true
		}
	}
	dir, file, cut := strings.Cut(rel, "/")
	kind = strings.TrimSuffix(dir, "s")
	if !cut || dir != kind+"s" || strings.Contains(file, "/") {
		return "", "", false
	}
	for _, e := range a.Exts(kind) {
		if n, ok := strings.CutSuffix(file, e); ok {
			return kind, n, true
		}
	}
	return "", "", false
}

type Subscription struct {
	Provider string `json:"provider" schema:"required"`
	// Signin: the file where the harness keeps its sign-in's end, when it keeps one (abox harness status and the
	// doctor say the date; nothing else of the file is read or shown).
	Signin *SigninFile `json:"signin,omitempty"`
}

// SigninFile: File, a path in the agents' home (REL) inside one of the harness's reserved_home paths, a JSON file;
// EndsAt, the dotted path of keys in it to the sign-in's end, a number of milliseconds since the epoch.
type SigninFile struct {
	File   string `json:"file" schema:"required"`
	EndsAt string `json:"ends_at" schema:"required"`
}

// signinField: ends_at's dotted path of JSON keys, at most eight.
var signinField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}(\.[A-Za-z_][A-Za-z0-9_]{0,63}){0,7}$`)

// checkSigninFile: the sign-in file is the harness's own (inside a reserved_home path) and its field a key path.
func checkSigninFile(p *problems, at string, s *SigninFile, reserved []string) {
	own := func(home string) bool {
		rel := strings.TrimPrefix(home, "~/")
		return s.File == rel || strings.HasPrefix(s.File, rel+"/")
	}
	if !cleanRelative(s.File) || !slices.ContainsFunc(reserved, own) {
		p.add("%s.subscription.signin.file: %q must be a path in the agents' home (REL) inside one of its reserved_home paths", at, s.File)
	}
	if !signinField.MatchString(s.EndsAt) {
		p.add("%s.subscription.signin.ends_at: %q must be a dotted path of JSON keys (such as a.b)", at, s.EndsAt)
	}
}

// Auth: the harness's sign-in argvs, each starting with a file in the extension's folder.
type Auth struct {
	Login  []string `json:"login" schema:"required"`
	Logout []string `json:"logout" schema:"required"`
	Status []string `json:"status" schema:"required"`
}

// Verb: the argv of verb (login, logout, status), nil for another.
func (a *Auth) Verb(verb string) []string {
	if a == nil {
		return nil
	}
	return map[string][]string{"login": a.Login, "logout": a.Logout, "status": a.Status}[verb]
}

// AuthPackageDir: /opt/abox/ID/, where an auth argv's binary may be.
func AuthPackageDir(id string) string { return "/opt/abox/" + id + "/" }

var aliasPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// HarnessProfile: m's agent-harness@1 block, nil when none.
func (m *Manifest) HarnessProfile() *Provide {
	if m == nil {
		return nil
	}
	p, ok := m.Provides[HarnessContract]
	if !ok {
		return nil
	}
	return &p
}

// checkEnvPrefixes: a harness's or a repo host's env_prefixes: each a variable prefix that overlaps none of the core's
// reserved names and prefixes (coreEnvOverlap), so it adds to them and never replaces one.
func checkEnvPrefixes(p *problems, at string, prefixes []string) {
	for _, e := range prefixes {
		if !harnessEnvPrefixPattern.MatchString(e) {
			p.add("%s.env_prefixes: %q is not a variable prefix (capital letters, digits and _, ending in _)", at, e)
		} else if hit := coreEnvOverlap(e); hit != "" {
			p.add("%s.env_prefixes: %q overlaps the core's reserved names (%s)", at, e, hit)
		}
	}
}

// aboxFolders: what ~/.abox holds beside the harnesses' admin trees.
var aboxFolders = []string{"backups", "cache", "drafts", "prompts", "skills", "state"}

// CheckAdminDir: a harness's admin tree is a folder of its own right below ~/.abox. A client checks the name that a box
// gives too, before it reads that folder.
func CheckAdminDir(dir string) error {
	switch {
	case !idPattern.MatchString(dir):
		return fmt.Errorf("%q is not a folder's name (an id: lower-case letters, digits and -)", dir)
	case slices.Contains(aboxFolders, dir):
		return fmt.Errorf("%q is one of abox's own folders in ~/.abox", dir)
	}
	return nil
}

func (m *Manifest) checkHarnessProfile(p *problems, has Payload) {
	for _, k := range sortedKeys(m.Provides) {
		v, at := m.Provides[k], "provides."+k
		if k != HarnessContract {
			if len(v.EnvPrefixes) > 0 && k != RepoHostContract {
				p.add("%s: env_prefixes is a harness's (%s) or a repo host's (%s) only", at, HarnessContract, RepoHostContract)
			}
			if len(v.ReservedHome) > 0 || v.SkillsLink != "" || v.Subscription != nil || v.Auth != nil || v.Alias != "" || v.Admin != nil || v.Session != nil {
				p.add("%s: reserved_home, skills_link, subscription, auth, alias, admin and session are a harness's (%s) only", at, HarnessContract)
			}
			if k == RepoHostContract {
				checkEnvPrefixes(p, at, v.EnvPrefixes)
			}
			continue
		}
		for _, h := range v.ReservedHome {
			if rel, ok := strings.CutPrefix(h, "~/"); !ok || !cleanRelative(rel) {
				p.add("%s.reserved_home: %q must be a path in the agents' home (~/REL)", at, h)
			}
		}
		checkEnvPrefixes(p, at, v.EnvPrefixes)
		if v.SkillsLink != "" && !cleanRelative(v.SkillsLink) {
			p.add("%s.skills_link: %q must be a path in the agents' home (REL)", at, v.SkillsLink)
		}
		if v.Subscription != nil && !providerIDPattern.MatchString(v.Subscription.Provider) {
			p.add("%s.subscription.provider: %q is not a provider's id", at, v.Subscription.Provider)
		}
		if v.Subscription != nil && v.Subscription.Signin != nil {
			checkSigninFile(p, at, v.Subscription.Signin, v.ReservedHome)
		}
		if a := v.Auth; a != nil {
			for _, verb := range []string{"login", "logout", "status"} {
				argv := a.Verb(verb)
				switch {
				case len(argv) == 0:
					p.add("%s.auth.%s is empty: an argv, its first word a file in the extension's folder", at, verb)
				case strings.HasPrefix(argv[0], AuthPackageDir(m.ID)) && cleanRelative(strings.TrimPrefix(argv[0], AuthPackageDir(m.ID))):
					// its packages' place: the harness's binary
				case !cleanRelative(argv[0]):
					p.add("%s.auth.%s[0]: %q must be a file in the extension's folder (REL) or its packages' (%s...)", at, verb, argv[0], AuthPackageDir(m.ID))
				case has != nil && !has(argv[0]) && AuthorTooling(argv[0]):
					p.add("%s.auth.%s[0]: %s %s", at, verb, argv[0], missingWords(argv[0]))
				case has != nil && !has(argv[0]):
					p.add("%s.auth.%s[0]: %s is not a file in the extension's folder", at, verb, argv[0])
				}
				for _, w := range argv {
					if strings.ContainsFunc(w, isControl) {
						p.add("%s.auth.%s: a word holds a control character", at, verb)
					}
				}
			}
		}
		if a := v.Admin; a != nil {
			if err := CheckAdminDir(a.Dir); err != nil {
				p.add("%s.admin.dir: %v", at, err)
			}
			if len(a.Kinds) == 0 {
				p.add("%s.admin.kinds is empty: each kind and its file extension (\"agent\": \".md\")", at)
			}
			for _, kind := range sortedKeys(a.Kinds) {
				if !adminKindPattern.MatchString(kind) {
					p.add("%s.admin.kinds: %q is not a kind's word", at, kind)
					continue
				}
				switch exts := a.Exts(kind); {
				case !adminKindValue.MatchString(a.Kinds[kind]):
					p.add("%s.admin.kinds.%s: %q is neither file extensions (\".md\", \".js .ts\") nor a file's name (config.json)", at, kind, a.Kinds[kind])
				case len(slices.Compact(slices.Sorted(slices.Values(exts)))) != len(exts):
					p.add("%s.admin.kinds.%s: an extension is given twice", at, kind)
				}
			}
		}
		if v.Session != nil {
			m.checkSession(p, at, v, has)
		}
		if v.Alias != "" {
			switch {
			case !aliasPattern.MatchString(v.Alias):
				p.add("%s.alias: %q is not a command word (lower-case letters, digits and -)", at, v.Alias)
			case !Trusted(m):
				p.add("%s.alias: only a trusted extension (one of the release's) claims an alias", at)
			case isCoreWord(v.Alias):
				p.add("%s.alias: %q is one of abox's own commands", at, v.Alias)
			}
		}
	}
}

// CoreWord: abox's own top-level command words (set by the CLI's registry; nil asks CoreWords).
var CoreWord func(word string) bool

func isCoreWord(word string) bool {
	if CoreWord != nil {
		return CoreWord(word)
	}
	return slices.Contains(CoreWords, word)
}

// provideURLPattern: loopback and a port, no path (abox asks URL/health).
var provideURLPattern = regexp.MustCompile(`^http://127\.0\.0\.1:(\{\{options\.[a-z0-9_.]+\}\}|[1-9][0-9]{0,4})$`)

// Registry: the contracts the manifest checks know, a provided one it cannot find refused (nil: MachineContracts).
var Registry ContractLookup

var machineContracts = sync.OnceValue(BinaryContracts)

// MachineContracts: the contracts this binary knows, its own copies (BinaryContracts, held equal to the release's
// contracts/ by a test), on a box and on a client alike. Never the box's /opt/abox/contracts: an upgrade runs the new
// binary while that folder is still the replaced release's, which this release's contract.json rules may refuse. The
// revision check reads the same copies.
func MachineContracts() ContractLookup { return machineContracts() }

func knownContract(name string) error {
	lookup := Registry
	if lookup == nil {
		lookup = MachineContracts()
	}
	_, err := lookup(name)
	return err
}

func (m *Manifest) checkContracts(p *problems) {
	for _, k := range sortedKeys(m.Provides) {
		n, err := contract.ParseName(k)
		if err != nil {
			p.add("provides: %v", err)
			continue
		}
		if err := knownContract(k); err != nil {
			p.add("provides: %v", err)
			continue
		}
		if slices.Contains(CoreContracts, k) {
			p.add("provides.%s: %s is the core's own contract (agentd provides it). An extension consumes it, with consumes.%s, and never provides it", k, k, k)
			continue
		}
		at, name, url := "provides."+k, m.Provides[k].Service, m.Provides[k].URL
		switch s, ok := m.Services[name]; {
		case name == "":
			p.add("%s.service is empty. Name the extension's service that serves it", at)
		case !ok:
			p.add("%s.service %q is not one of the extension's services", at, name)
		// an agents' service provides only a contract whose provider runs as the agents
		case s.Account() == AsAgents && ProviderAccounts[k] != AsAgents:
			p.add("%s.service: %s is an agents' service, but a provider must be a system service, which systemd hands the contract's socket", at, name)
		// security: a provider run as the agents loads the active harness's provider keys, so only a trusted (release)
		// extension provides it
		case ProviderAccounts[k] == AsAgents && !Trusted(m):
			p.add("%s: only a trusted extension (one of the release's, origin %s) can provide it, because its unit runs as the agents with the harness's provider keys", at, OriginAbox)
		// and such a contract is provided by an agents' service only
		case ProviderAccounts[k] == AsAgents && s.Account() != AsAgents:
			p.add("%s.service: %s is not an agents' service, but %s's provider runs as the agents (as: agents)", at, name, k)
		// a URL contract's provider is a oneshot starting what serves it outside the sandbox (a sandboxed service
		// cannot serve the loopback); a socket contract's is a long-running service handed the socket
		case slices.Contains(URLContracts, k) && s.Kind() != ServiceOneshot:
			p.add("%s.service: %s is a long-running service, which abox's sandbox keeps off the box's loopback, where %s is served. Provide it from a oneshot service that starts what serves it (a Compose project, as Memory does), with %s.url", at, name, k, at)
		case slices.Contains(URLContracts, k) && url == "":
			p.add("%s.url is missing. %s is served on the box's loopback, so give the URL that %s serves on: http://127.0.0.1:PORT", at, k, name)
		case !slices.Contains(URLContracts, k) && s.Kind() == ServiceOneshot:
			p.add("%s.service: %s is a oneshot service, with no process to hand %s's socket to. Provide it from a long-running service", at, name, k)
		case !slices.Contains(URLContracts, k) && url != "":
			p.add("%s.url: %s is served on the socket systemd holds for its provider, never on a URL", at, k)
		}
		if r := m.Provides[k].Revision; r != nil && (*r < 1 || *r > RevisionMax) {
			p.add("%s.revision %d must be 1-%d: the contract's revision the provider is built for (no key: 1)", at, *r, RevisionMax)
		}
		if url != "" {
			if !provideURLPattern.MatchString(url) {
				p.add("%s.url must be http://127.0.0.1:PORT, PORT a number or {{options.NAME}} (no path)", at)
			} else if err := optionPlaceholders(url, m.Options); err != nil {
				p.add("%s.url: %v", at, err)
			}
		}
		if _, clash := m.Services[n.Slug()]; clash {
			p.add("services.%s: its unit has the same name as %s's socket (%s-%s). Rename the service", n.Slug(), k, unitNamespace(m.ID), n.Slug())
		}
	}
}

type ContractLookup func(name string) (*contract.Contract, error)

// KnownContracts: the registry's contracts (REGISTRY/NAME@MAJOR/contract.json), each read once. Safe for
// concurrent lookups.
func KnownContracts(read func(string) ([]byte, error), registry string) ContractLookup {
	type loaded struct {
		c   *contract.Contract
		err error
	}
	var mu sync.Mutex
	seen := map[string]loaded{}
	return func(name string) (*contract.Contract, error) {
		mu.Lock()
		defer mu.Unlock()
		if l, ok := seen[name]; ok {
			return l.c, l.err
		}
		c, err := contract.Load(read, registry, name)
		if errors.Is(err, fs.ErrNotExist) {
			err = fmt.Errorf("%s is not one of abox's contracts (no %s in its registry)", name, filepath.Join(contract.RegistryDir, name))
		}
		seen[name] = loaded{c, err}
		return c, err
	}
}

// contractNamePattern: the schema's form; contract.ParseName is the exact rule.
var contractNamePattern = box.ContractName
