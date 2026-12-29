package ext

import (
	"regexp"
	"slices"
	"strings"
)

// Session: how the person's session runs this harness (agent-harness@1's, a trusted extension's). The core keeps the
// generic parts: the picker, the prepare, the sandbox, systemd-run --pty as the person, the server's life and its port
// check, the audit and the two cost readers; the block says only what is the harness's.
//
//	"session": {
//	  "tui":    { "run": "bin/my-tui-wrapper", "folder_arg": true, "env": ["MYHARNESS_X=1"] },
//	  "server": { "run": "bin/my-server-wrapper", "binary": "/opt/abox/ID/bin/my", "reads": ["config.json"],
//	              "keys": true, "env": ["MYHARNESS_DIR={{config_dir}}/session"] },
//	  "bind":   "/etc/myharness",
//	  "key":    "provider",
//	  "prefs":  [{ "path": ".config/myharness/tui.json", "max": 16384, "json": true }],
//	  "cost":   { "server": { "path": "/api/stats?tools=none", "user": "me", "at": ["data", "cost"] } }
//	}
type Session struct {
	TUI    *SessionTUI    `json:"tui" schema:"required"`
	Server *SessionServer `json:"server,omitempty"`
	// Bind: /etc/NAME, where the harness's session folder ({{config_dir}}/session) is bound read-only in the TUI's
	// sandbox; uninstall removes the mount point when it is empty.
	Bind string `json:"bind,omitempty"`
	// Key: the provider (the subscription's) whose sealed key the TUI loads when the store holds it; without it the
	// session runs on the harness's own sign-in.
	Key   string        `json:"key,omitempty"`
	Prefs []SessionPref `json:"prefs,omitempty"`
	Cost  *SessionCost  `json:"cost" schema:"required"`
}

// SessionTUI: the terminal program, run as the person in the session's folder. Name: the program as the person knows
// it, which the session verb's help and its exit name (the manifest's name when empty: a harness may drive a program
// that has a name of its own). FolderArg: the folder is also its last argument (after the person's). Env: NAME=VALUE,
// in order, after the core's.
type SessionTUI struct {
	Run       string   `json:"run" schema:"required"`
	Name      string   `json:"name,omitempty"`
	FolderArg bool     `json:"folder_arg,omitempty"`
	Env       []string `json:"env,omitempty"`
}

// SessionServer: the person's own server, which the TUI attaches to. The core runs it as abox-dev-ID.service on its own
// port, with a password it writes in /run/abox/dev-ID (the folder 0700, the file 0600). Binary: the harness's program
// (its packages' file); Reads: files of the harness's session folder the server reads at start (a newer one, or a newer
// binary, restarts it); Keys: it loads the deployed configuration's sealed provider keys; Env: NAME=VALUE, in order,
// after the core's.
type SessionServer struct {
	Run    string   `json:"run" schema:"required"`
	Binary string   `json:"binary" schema:"required"`
	Reads  []string `json:"reads,omitempty"`
	Keys   bool     `json:"keys,omitempty"`
	Env    []string `json:"env,omitempty"`
}

// SessionPref: one of the person's files the client carries to the box (Path in the home, Max bytes at most, JSON when
// it must be valid JSON).
type SessionPref struct {
	Path string `json:"path" schema:"required"`
	Max  int    `json:"max" schema:"required"`
	JSON bool   `json:"json,omitempty"`
}

// SessionCost: where the session's cost is read, one of the core's two readers.
type SessionCost struct {
	Server   *CostServer `json:"server,omitempty"`
	HomeJSON *CostFile   `json:"home_json,omitempty"`
}

// CostServer: the server's stats: GET PATH with from and to (milliseconds), basic auth as User with the server's
// password; At: the cost's place in the answer.
type CostServer struct {
	Path string   `json:"path" schema:"required"`
	User string   `json:"user" schema:"required"`
	At   []string `json:"at" schema:"required"`
}

// CostFile: a JSON file in the person's home; At: the cost's place in it ({folder} is the session's folder). The
// session's cost is known when the object holding it changed during the session.
type CostFile struct {
	File string   `json:"file" schema:"required"`
	At   []string `json:"at" schema:"required"`
}

// SessionPrefMax: a pref's size limit at most (64 KiB).
const SessionPrefMax = 64 << 10

var (
	// sessionEnvPattern: NAME=VALUE.
	sessionEnvPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*=`)
	// sessionBindPattern: /etc/NAME, one folder.
	sessionBindPattern = regexp.MustCompile(`^/etc/[a-z0-9][a-z0-9._-]{0,63}$`)
	// sessionPlaceholder: {{config_dir}} (the harness's config folder) and {{home}} (the person's home).
	sessionPlaceholder = regexp.MustCompile(`\{\{[^}]*\}\}`)
	costPathPattern    = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*(\?[A-Za-z0-9._~=&-]*)?$`)
	costWordPattern    = regexp.MustCompile(`^([A-Za-z0-9_.-]{1,64}|\{folder\})$`)
)

// SessionPlaceholders: the words an env VALUE may hold.
var SessionPlaceholders = []string{"{{config_dir}}", "{{home}}"}

func (m *Manifest) checkSession(p *problems, at string, v Provide, has Payload) {
	s := v.Session
	at += ".session"
	if !Trusted(m) {
		p.add("%s: only a trusted extension (one of the release's) declares a session", at)
		return
	}
	if s.TUI == nil {
		p.add("%s.tui is missing: the terminal program, a file in the extension's folder", at)
	} else {
		m.checkProgram(p, at+".tui.run", s.TUI.Run, has)
		checkSessionEnv(p, at+".tui.env", s.TUI.Env, v.EnvPrefixes)
	}
	if sv := s.Server; sv != nil {
		m.checkProgram(p, at+".server.run", sv.Run, has)
		if rel, ok := strings.CutPrefix(sv.Binary, AuthPackageDir(m.ID)); !ok || !cleanRelative(rel) {
			p.add("%s.server.binary: %q must be a file in the extension's packages (%s...)", at, sv.Binary, AuthPackageDir(m.ID))
		}
		for _, r := range sv.Reads {
			if !cleanRelative(r) {
				p.add("%s.server.reads: %q must be a file in the harness's session folder (REL)", at, r)
			}
		}
		checkSessionEnv(p, at+".server.env", sv.Env, v.EnvPrefixes)
	}
	if s.Bind != "" {
		name := strings.TrimPrefix(s.Bind, "/etc/")
		if !sessionBindPattern.MatchString(s.Bind) || strings.HasPrefix(name, "abox") {
			p.add("%s.bind: %q must be one folder under /etc (/etc/NAME), outside abox's own", at, s.Bind)
		}
	}
	if s.Key != "" && (v.Subscription == nil || s.Key != v.Subscription.Provider) {
		p.add("%s.key: %q must be the subscription's provider (provides.%s.subscription.provider)", at, s.Key, HarnessContract)
	}
	seen := map[string]bool{}
	for _, f := range s.Prefs {
		switch {
		case !cleanRelative(f.Path):
			p.add("%s.prefs: %q must be a file in the person's home (REL)", at, f.Path)
		case seen[f.Path]:
			p.add("%s.prefs: %q is given twice", at, f.Path)
		}
		seen[f.Path] = true
		if f.Max < 1 || f.Max > SessionPrefMax {
			p.add("%s.prefs: %s's max %d must be 1 to %d bytes (64 KiB)", at, f.Path, f.Max, SessionPrefMax)
		}
	}
	m.checkSessionCost(p, at+".cost", s)
}

func (m *Manifest) checkSessionCost(p *problems, at string, s *Session) {
	c := s.Cost
	switch {
	case c == nil:
		p.add("%s is missing: server (the server's stats) or home_json (a JSON file in the person's home)", at)
		return
	case (c.Server == nil) == (c.HomeJSON == nil):
		p.add("%s: give one of server (the server's stats) and home_json (a JSON file in the person's home)", at)
		return
	}
	if cs := c.Server; cs != nil {
		if s.Server == nil {
			p.add("%s.server: the session has no server (session.server)", at)
		}
		if !costPathPattern.MatchString(cs.Path) {
			p.add("%s.server.path: %q must be the stats' path on the server (/PATH, a fixed query allowed)", at, cs.Path)
		}
		if !idPattern.MatchString(cs.User) {
			p.add("%s.server.user: %q is not a user's name (lower-case letters, digits and -)", at, cs.User)
		}
		checkCostAt(p, at+".server.at", cs.At)
	}
	if cf := c.HomeJSON; cf != nil {
		if !cleanRelative(cf.File) {
			p.add("%s.home_json.file: %q must be a file in the person's home (REL)", at, cf.File)
		}
		checkCostAt(p, at+".home_json.at", cf.At)
	}
}

func checkCostAt(p *problems, at string, words []string) {
	if len(words) == 0 {
		p.add("%s is empty: the cost's place, key by key", at)
	}
	for _, w := range words {
		if !costWordPattern.MatchString(w) {
			p.add("%s: %q is not a key (letters, digits, _ . -, or {folder})", at, w)
		}
	}
}

// checkProgram: word is a file in the extension's folder (REL, in the payload) or its packages' (/opt/abox/ID/REL).
func (m *Manifest) checkProgram(p *problems, at, word string, has Payload) {
	switch {
	case strings.HasPrefix(word, AuthPackageDir(m.ID)) && cleanRelative(strings.TrimPrefix(word, AuthPackageDir(m.ID))):
	case !cleanRelative(word):
		p.add("%s: %q must be a file in the extension's folder (REL) or its packages' (%s...)", at, word, AuthPackageDir(m.ID))
	case has != nil && !has(word) && AuthorTooling(word):
		p.add("%s: %s %s", at, word, missingWords(word))
	case has != nil && !has(word):
		p.add("%s: %s is not a file in the extension's folder", at, word)
	}
}

// checkSessionEnv: each NAME=VALUE's NAME under the harness's env_prefixes, given once, its VALUE with no control
// character and only the known placeholders.
func checkSessionEnv(p *problems, at string, env, prefixes []string) {
	seen := map[string]bool{}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch {
		case !sessionEnvPattern.MatchString(kv):
			p.add("%s: %q is not NAME=VALUE (NAME capital letters, digits and _)", at, kv)
			continue
		case !slices.ContainsFunc(prefixes, func(pre string) bool { return strings.HasPrefix(name, pre) }):
			p.add("%s: %s is not under the harness's env_prefixes (%s)", at, name, strings.Join(prefixes, ", "))
		case seen[name]:
			p.add("%s: %s is given twice", at, name)
		}
		seen[name] = true
		if strings.ContainsFunc(value, isControl) {
			p.add("%s: %s's value holds a control character", at, name)
		}
		for _, ph := range sessionPlaceholder.FindAllString(value, -1) {
			if !slices.Contains(SessionPlaceholders, ph) {
				p.add("%s: %s's value holds %s (only %s)", at, name, ph, strings.Join(SessionPlaceholders, " and "))
			}
		}
	}
}
