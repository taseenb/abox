package apply

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The agents' MCP servers (agents.mcp_servers): the render request lists each configured extension's servers, the box's
// Node and the placed script; the harness's write places each server's folder in the agents' own ~/.ID/mcp/NAME/ (the
// agents cannot read an installed tree), at each render as the plugins' configurations are written, and removes a
// recorded extension's folders there that no server names any more. A changed folder is swapped in whole, and owes the
// harness a restart when a file it reads at start lists the server.

// harnessMCPServer: one server in the render request: its extension, name, command (Node, the placed script) and
// environment, placeholders filled.
type harnessMCPServer struct {
	Ext     string            `json:"ext"`
	Name    string            `json:"name"`
	Command []string          `json:"command"`
	Env     map[string]string `json:"env"`
}

// mcpPlacement: a server's source in its extension's tree (a folder, or the script alone at the tree's root) and its
// folder in the agents' home.
type mcpPlacement struct {
	Ext, Name, Src, Dest, File string
}

// keyNames: the variables of provider-env's `NAME credential` lines (box.EnvBody), the keys the harness's environment
// holds.
func keyNames(lines []string) []string {
	var out []string
	for _, l := range lines {
		if name, _, ok := strings.Cut(l, " "); ok {
			out = append(out, name)
		}
	}
	return out
}

// mcpCommand: a server's command, run by env with each provider key unset: the harness starts it with its own
// environment, which holds the keys. With no key it is the command itself.
func mcpCommand(keys, command []string) []string {
	if len(keys) == 0 {
		return command
	}
	out := []string{"/usr/bin/env"}
	for _, k := range keys {
		out = append(out, "-u", k)
	}
	return append(out, command...)
}

// aboxMCPSource: abox's own MCP server's folder in the tree (runner/src/mcp/abox-mcp.ts), its script
// beside its kit, the folder placed whole; the runner's files reach the tree with the runner (life/runtime.go).
const aboxMCPSource, aboxMCPRun = "runner/src/mcp", "abox-mcp.ts"

// mcpServers: abox's own server (ext.AboxMCP, the core's: no environment) and the configured extensions' servers by
// name, and their placements; keys: the provider keys' variables, which each server's command unsets.
func (b *Harness) mcpServers(cat ext.Catalog, desired ext.Desired, keys []string) ([]harnessMCPServer, []mcpPlacement, error) {
	agents := b.Agents()
	own := ext.InHome(agents.Home, ext.MCPPlace(ext.AboxMCP, ext.AboxMCP))
	servers := []harnessMCPServer{{Ext: ext.AboxMCP, Name: ext.AboxMCP, Env: map[string]string{},
		Command: mcpCommand(keys, []string{ext.NodeBin(b.P.Tree), filepath.Join(own, aboxMCPRun)})}}
	places := []mcpPlacement{{Ext: ext.AboxMCP, Name: ext.AboxMCP, Dest: own, Src: filepath.Join(b.Src, filepath.FromSlash(aboxMCPSource))}}
	for eid, options := range desired {
		m := cat[eid]
		for _, name := range m.MCPServerNames() {
			s := m.Agents.MCPServers[name]
			env := map[string]string{}
			for k, v := range s.Env {
				filled, err := ext.Fill(v, ext.Values{Options: options, Home: agents.Home, UID: agents.UID})
				if err != nil {
					return nil, nil, fmt.Errorf("extension %s: agents.mcp_servers.%s.env.%s: %w", eid, name, k, err)
				}
				env[k] = filled
			}
			servers = append(servers, harnessMCPServer{Ext: eid, Name: name, Env: env,
				Command: mcpCommand(keys, []string{ext.NodeBin(b.P.Tree), ext.InHome(agents.Home, s.PlacedRun(eid, name))})})
			p := mcpPlacement{Ext: eid, Name: name, Dest: ext.InHome(agents.Home, ext.MCPPlace(eid, name))}
			if dir := s.SourceDir(); dir != "" {
				p.Src = filepath.Join(m.Dir, filepath.FromSlash(dir))
			} else {
				p.Src, p.File = filepath.Join(m.Dir, filepath.FromSlash(s.Run)), filepath.Base(s.Run)
			}
			places = append(places, p)
		}
	}
	// by (name, extension), whatever the desired map's order: the request is the same at every config sync
	sort.SliceStable(servers, func(i, j int) bool {
		return servers[i].Name < servers[j].Name || servers[i].Name == servers[j].Name && servers[i].Ext < servers[j].Ext
	})
	sort.SliceStable(places, func(i, j int) bool {
		return places[i].Name < places[j].Name || places[i].Name == places[j].Name && places[i].Ext < places[j].Ext
	})
	return servers, places, nil
}

// placeMCPServers brings each server's folder in ~/.ID/mcp/NAME/ to its source through the agents' home (theirs, 0700;
// a link on the way or in the source is refused): a folder that already holds the source's files is kept, else a copy
// staged beside it (.NAME.new-*) is renamed over it. It removes the folders of ~/.ID/mcp/ of each recorded extension
// that no placement names. changed: the servers whose folder held other files (their harness may hold the old code).
// A server that cannot be placed (a link at ~/.ID, a link in its source) is its extension's failure: the others are
// placed, and the error is an *ExtensionsFailed naming it.
func (b *Harness) placeMCPServers(places []mcpPlacement) (changed []mcpPlacement, err error) {
	ids := map[string]bool{}
	if in, err := box.LoadInstance(b.S.FS, b.P.Instance); err == nil {
		if state, err := ext.StateOf(in); err == nil {
			for _, id := range state.IDs() {
				ids[id] = true
			}
		}
	}
	for _, p := range places {
		ids[p.Ext] = true
	}
	homeDir := b.Agents().Home
	mcpDir := func(id string) string { return ext.InHome(homeDir, ext.Namespace(id)+"/"+ext.MCPDir) }
	// the home is opened only when there is a server to place or a recorded extension's ~/.ID/mcp to look at
	if homeDir == "" || len(places) == 0 && !slices.ContainsFunc(slices.Collect(maps.Keys(ids)), func(id string) bool {
		_, err := b.S.FS.Lstat(mcpDir(id))
		return err == nil
	}) {
		return nil, nil
	}
	home, err := b.agentsHome()
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	named, failed := map[string]bool{}, &ExtensionsFailed{}
	fails := func(id string) bool { return slices.Contains(failed.IDs(), id) }
	for _, p := range places {
		named[p.Dest] = true
		if fails(p.Ext) {
			continue
		}
		err := EnsureNamespaceDirs(home, homeDir, p.Ext, filepath.Dir(p.Dest))
		if err != nil {
			err = fmt.Errorf("its MCP server %s: %w", p.Name, err)
		} else if _, there := home.Lstat(p.Dest); there == nil && placedHolds(b.S.FS, home, p) {
			continue
		} else if err = swapMCPServer(home, p); err == nil && there == nil {
			changed = append(changed, p)
		}
		switch {
		case err == nil:
		case p.Ext == ext.AboxMCP:
			// abox's own server is the core's: the apply fails
			return changed, fmt.Errorf("abox's MCP server: %w", err)
		default:
			failed.Failures = append(failed.Failures, ExtensionFailure{p.Ext, err})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		dir := mcpDir(id)
		if fails(id) {
			continue
		}
		entries, err := home.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if gone := filepath.Join(dir, e.Name()); !named[gone] {
				if err := home.RemoveAll(gone); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(failed.Failures) > 0 {
		return changed, failed
	}
	return changed, nil
}

// placedHolds: whether p's folder holds its source's files (each one's bytes and mode) and folders, and nothing else; a
// link on either side never does.
func placedHolds(fsys sys.FS, home *sys.Home, p mcpPlacement) bool {
	want := map[string]fs.FileInfo{}
	from := map[string]string{}
	err := fsys.Walk(p.Src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(p.Src, path)
		if p.File != "" {
			rel = p.File
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			return fs.ErrInvalid
		}
		want[rel], from[rel] = info, path
		return nil
	})
	if err != nil {
		return false
	}
	seen := 0
	var walk func(rel string) bool
	walk = func(rel string) bool {
		entries, err := home.ReadDir(filepath.Join(p.Dest, rel))
		if err != nil {
			return false
		}
		for _, e := range entries {
			at := filepath.Join(rel, e.Name())
			w, ok := want[at]
			if seen++; !ok || w.IsDir() != e.IsDir() {
				return false
			}
			if w.IsDir() {
				if !walk(at) {
					return false
				}
				continue
			}
			placed, info, err := home.ReadRegular(filepath.Join(p.Dest, at), w.Size())
			if err != nil || info.Mode().Perm() != w.Mode().Perm() {
				return false
			}
			if source, err := fsys.ReadFile(from[at]); err != nil || !bytes.Equal(placed, source) {
				return false
			}
		}
		return true
	}
	return walk("") && seen == len(want)
}

// swapMCPServer copies p's source into a folder staged beside its place (.NAME.new-*) and renames it over the place,
// as the plugins' runtime is swapped (sys.Home.SwapIn): on Linux a server started meanwhile finds the old files or the
// new ones, never none.
func swapMCPServer(home *sys.Home, p mcpPlacement) error {
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	parent, prefix, tag := filepath.Dir(p.Dest), "."+filepath.Base(p.Dest)+".", hex.EncodeToString(suffix[:])
	stage, old := filepath.Join(parent, prefix+"new-"+tag), filepath.Join(parent, prefix+"old-"+tag)
	defer func() { _ = home.RemoveAll(stage) }()
	if err := home.EnsureDir(stage, 0o700); err != nil {
		return err
	}
	to := stage
	if p.File != "" {
		to = filepath.Join(stage, p.File)
	}
	if err := home.CopyIn(p.Src, to); err != nil {
		return fmt.Errorf("could not place the MCP server %s in %s: %w", p.Name, p.Dest, err)
	}
	if err := home.Chmod(stage, 0o700); err != nil {
		return err
	}
	return home.SwapIn(stage, p.Dest, old)
}

// mcpHeldAtStart: whether a file the render names as read at start (a restart input it lists) names one of the changed
// servers' folders. That harness starts the server with itself and keeps it, so the new files need its restart. Only
// the inputs a render lists count: one that lists none names no file it reads at start.
func mcpHeldAtStart(r HarnessRender, changed []mcpPlacement) bool {
	for rel, text := range r.Files {
		if !slices.ContainsFunc(r.Restart, func(in string) bool { return rel == in || strings.HasPrefix(rel, in+"/") }) {
			continue
		}
		if slices.ContainsFunc(changed, func(p mcpPlacement) bool { return strings.Contains(text, p.Dest+"/") }) {
			return true
		}
	}
	return false
}
