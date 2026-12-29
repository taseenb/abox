package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"sync"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Box is a registered box. The registry holds no secrets: keys, agents and host keys are ssh's.
type Box struct {
	Name    string `json:"name"`
	Dest    string `json:"dest"`
	WebPort int    `json:"web_port,omitempty"` // the local port of the box's web tunnel; 0: FirstWebPort
	Place   string `json:"place,omitempty"`    // where it is (Places), as its person said; empty: by its address
}

// FirstWebPort is the first box's local web port, later boxes taking the next free one. It is above a box's own ports
// (box.PortBlockFirst to box.PortBlockLast), which a VM on this machine can forward to its 127.0.0.1.
const FirstWebPort = box.PageBlockFirst

type registryFile struct {
	Schema  int    `json:"schema"`
	Default string `json:"default,omitempty"`
	Boxes   []Box  `json:"boxes"`
	// SudoRemember: how long the sudo agent keeps a typed sudo password (a Go duration; empty: 48h; "0": not past
	// the command).
	SudoRemember string `json:"sudo_remember,omitempty"`
}

const registrySchema = 1

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// reservedWords: command words no box may be named after, so a name stays free when a verb is added (registry_test).
var reservedWords = map[string]bool{
	"install": true, "uninstall": true, "purge": true, "purge-retained": true, "upgrade": true,
	"status": true, "doctor": true, "config": true, "repos": true, "auth": true, "provider": true, "model": true,
	"pause": true, "resume": true, "standby": true, "history": true, "run": true, "backup": true, "restore": true, "export": true,
	"logs": true, "journal": true, "web": true, "version": true, "help": true, "commands": true, "box": true, "self": true, "disconnect": true,
	"remember": true, "lock": true, "project": true, "push": true, "session": true,
}

func ConfigPath(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "abox", "boxes.json"), nil
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, ".config", "abox", "boxes.json"), nil
	}
	return "", errors.New("cannot find your home directory. Set HOME or XDG_CONFIG_HOME")
}

type Registry struct {
	fs       sys.FS
	path     string
	boxes    []Box
	def      string
	remember string
}

func Load(fsys sys.FS, path string) (*Registry, error) {
	r := &Registry{fs: fsys, path: path}
	raw, err := fsys.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the box registry %s: %w", path, err)
	}
	var f registryFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("the box registry %s is damaged: %v. Fix the file or remove it", path, err)
	}
	if f.Schema > registrySchema {
		return nil, fmt.Errorf("the box registry %s was written by a newer abox (schema %d). Update this client with abox update --client-only", path, f.Schema)
	}
	r.boxes = f.Boxes
	r.remember = f.SudoRemember
	if _, ok := r.Get(f.Default); ok {
		r.def = f.Default // a default naming no registered box (a hand edit) is no default
	}
	return r, nil
}

func (r *Registry) Path() string { return r.path }

func (r *Registry) Boxes() []Box {
	out := append([]Box{}, r.boxes...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) Get(name string) (Box, bool) {
	for _, b := range r.boxes {
		if b.Name == name {
			return b, true
		}
	}
	return Box{}, false
}

func ValidateName(name string, reserved func(string) bool) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%q is not a valid box name. Use up to 32 lower-case letters, digits and hyphens, starting with a letter", name)
	}
	if reservedWords[name] || (reserved != nil && reserved(name)) {
		return fmt.Errorf("%q is an abox command, so it cannot be a box name", name)
	}
	return nil
}

func (r *Registry) Add(b Box, reserved func(string) bool) error {
	if err := ValidateName(b.Name, reserved); err != nil {
		return err
	}
	if _, err := ParseDest(b.Dest); err != nil {
		return err
	}
	if b.WebPort < 0 || b.WebPort > 65535 {
		return fmt.Errorf("%d is not a port", b.WebPort)
	}
	if box.InPortBlock(b.WebPort) {
		return fmt.Errorf("%d is one of a box's own ports (%s), which a VM on this machine can forward here. Leave out --web-port to use the next free one", b.WebPort, box.PortBlockWords())
	}
	if _, exists := r.Get(b.Name); exists {
		return fmt.Errorf("a box named %q is already registered. Run abox remove %s first", b.Name, b.Name)
	}
	if holder := r.webPortHolder(b.WebPort); b.WebPort != 0 && holder != "" {
		return fmt.Errorf("web port %d is already used by %s. Each box's tunnel needs its own port. Leave out --web-port to use the next free one", b.WebPort, holder)
	}
	if b.WebPort == 0 {
		b.WebPort = r.nextWebPort()
	}
	r.boxes = append(r.boxes, b)
	if r.def == "" {
		r.def = b.Name
	}
	return nil
}

func (r *Registry) webPortHolder(port int) string {
	for _, b := range r.boxes {
		if b.WebPort == port {
			return b.Name
		}
	}
	return ""
}

// nextWebPort: the first port from FirstWebPort that no box holds, never one of a box's own.
func (r *Registry) nextWebPort() int {
	for port := FirstWebPort; port <= 65535; port++ {
		if r.webPortHolder(port) == "" && !box.InPortBlock(port) {
			return port
		}
	}
	return 0
}

// AssignWebPorts gives each box a local web port of its own, in name order: a box sharing a port (the first by name
// keeps it) is shared; a box on one of a box's own ports (a registry edited by hand; one box alone
// too) is inBlock. A single box with no port keeps FirstWebPort. The caller saves.
func (r *Registry) AssignWebPorts() (shared, inBlock []string) {
	seen := map[int]bool{}
	for _, b := range r.Boxes() {
		switch {
		case box.InPortBlock(b.WebPort):
			inBlock = append(inBlock, b.Name)
		case b.WebPort == 0 && len(r.boxes) < 2:
			continue
		case b.WebPort != 0 && !seen[b.WebPort]:
			seen[b.WebPort] = true
			continue
		default:
			shared = append(shared, b.Name)
		}
		b.WebPort = 0
		r.set(b)
		b.WebPort = r.nextWebPort()
		r.set(b)
		seen[b.WebPort] = true
	}
	return shared, inBlock
}

func (r *Registry) set(b Box) {
	for i := range r.boxes {
		if r.boxes[i].Name == b.Name {
			r.boxes[i] = b
		}
	}
}

func (r *Registry) Remove(name string) error {
	for i, b := range r.boxes {
		if b.Name == name {
			r.boxes = append(r.boxes[:i], r.boxes[i+1:]...)
			if r.def == name {
				r.def = ""
			}
			return nil
		}
	}
	return fmt.Errorf("no box named %q. Run abox list to see the registered boxes", name)
}

func (r *Registry) Default() string { return r.def }

func (r *Registry) SetDefault(name string) error {
	if _, ok := r.Get(name); !ok {
		return fmt.Errorf("no box named %q. Run abox list to see the registered boxes", name)
	}
	r.def = name
	return nil
}

func (r *Registry) ClearDefault() { r.def = "" }

// SudoRemember is the registry's sudo_remember as written (empty: the default).
func (r *Registry) SudoRemember() string { return r.remember }

// SetSudoRemember sets sudo_remember; a value ParseRemember refuses is an error.
func (r *Registry) SetSudoRemember(value string) error {
	if _, err := ParseRemember(value); err != nil {
		return err
	}
	r.remember = value
	return nil
}

func (r *Registry) Save() error {
	if err := r.fs.EnsureDir(filepath.Dir(r.path), 0o700); err != nil {
		return fmt.Errorf("cannot create %s: %w", filepath.Dir(r.path), err)
	}
	raw, err := json.MarshalIndent(registryFile{Schema: registrySchema, Default: r.def, Boxes: r.Boxes(), SudoRemember: r.remember}, "", "  ")
	if err != nil {
		return err
	}
	return r.fs.WriteFile(r.path, append(raw, '\n'), 0o600)
}

// Resolver reads the registry once for a command. A long one (abox web) reads it again, or changes it, with Reload and
// Change: the registry they replace is never written to, so who holds it can go on reading it.
type Resolver struct {
	fs     sys.FS
	getenv func(string) string

	mu   sync.Mutex
	read bool
	reg  *Registry
	err  error
}

func NewResolver(fsys sys.FS, getenv func(string) string) *Resolver {
	return &Resolver{fs: fsys, getenv: getenv}
}

func (r *Resolver) Registry() (*Registry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.read {
		r.read = true
		path, err := ConfigPath(r.getenv)
		if err != nil {
			r.reg = &Registry{fs: r.fs}
			return r.reg, nil
		}
		r.reg, r.err = Load(r.fs, path)
	}
	return r.reg, r.err
}

// Reload reads the file again, for what another terminal changed. On an error, what was read before stays.
func (r *Resolver) Reload() error { return r.Change(nil) }

// Change edits the registry as the file is now and saves it, so it undoes nothing that another terminal did.
func (r *Resolver) Change(edit func(*Registry) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	path, err := ConfigPath(r.getenv)
	if err != nil {
		return err
	}
	reg, err := Load(r.fs, path)
	if err != nil {
		return err
	}
	if edit != nil {
		if err := edit(reg); err != nil {
			return err
		}
		if err := reg.Save(); err != nil {
			return err
		}
	}
	r.read, r.reg, r.err = true, reg, nil
	return nil
}

func (r *Resolver) Known(name string) (bool, error) {
	reg, err := r.Registry()
	if err != nil {
		return false, err
	}
	_, ok := reg.Get(name)
	return ok, nil
}

func (r *Resolver) Default() (string, error) {
	reg, err := r.Registry()
	if err != nil {
		return "", err
	}
	return reg.Default(), nil
}

func (r *Resolver) Names() ([]string, error) {
	reg, err := r.Registry()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, b := range reg.Boxes() {
		names = append(names, b.Name)
	}
	return names, nil
}
