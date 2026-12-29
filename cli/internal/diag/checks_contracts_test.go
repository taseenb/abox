package diag

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The contract fixtures: host-srv provides repo-host@1 from its service serve (github's stand-in), mem-srv memory@1.
var contractExts = map[string]string{
	"host-srv": `{"id": "host-srv", "version": "1.0.0", "name": "A repo host", "description": "Serves repo-host@1.",
  "services": {"serve": {"run": ["/bin/sleep", "infinity"]}}, "provides": {"repo-host@1": {"service": "serve"}}}`,
	"mem-srv": `{"id": "mem-srv", "version": "1.0.0", "name": "Memory's stand-in", "description": "Serves memory@1.",
  "services": {"serve": {"run": ["/bin/sleep", "infinity"]}}, "provides": {"memory@1": {"service": "serve"}}}`,
}

// addOutside puts an approved outside extension of files in the catalog (as addHello does) and returns its digest.
func (w *doctorWorld) addOutside(id string, files map[string][]byte) string {
	w.t.Helper()
	if m := string(files[ext.ManifestFile]); !strings.Contains(m, `"icon"`) { // every extension needs one
		files[ext.ManifestFile] = []byte(strings.Replace(m, "{", `{"icon": "icon.png", `, 1))
		files["icon.png"] = ext.PlaceholderIcon()
	}
	cat := box.OutsideCatalog(w.p)
	for rel, data := range files {
		w.write(strings.TrimPrefix(filepath.Join(cat, id, ext.OutsideTree, rel), w.root+"/"), string(data), 0o644)
	}
	digest := ext.DigestFiles(files)
	w.write(strings.TrimPrefix(filepath.Join(cat, id, ext.SourceFile), w.root+"/"), fmt.Sprintf(`{"v": 1, "kind": "git",
  "location": "https://example.com/%s", "ref": "v1.0.0", "commit": "1f7ed93", "digest": %q,
  "files": %d, "bytes": 1, "added_at": "2026-11-12T00:00:00Z", "added_by": "admin", "via": "cli"}`, id, digest, len(files)), 0o600)
	if err := os.Chmod(cat, box.OutsideCatalogMode); err != nil {
		w.t.Fatal(err)
	}
	return digest
}

// installContracts adds and records as installed outside-hello and the named contract fixtures.
func (w *doctorWorld) installContracts(ids ...string) {
	w.t.Helper()
	digests := map[string]string{helloID: w.addHello(false)}
	for _, id := range ids {
		digests[id] = w.addOutside(id, map[string][]byte{"extension.json": []byte(contractExts[id])})
	}
	var records []string
	for id, digest := range digests {
		records = append(records, `"`+id+`":{"v":3,"origin":"outside","version":"1.0.0","options_hash":"","status":"installed","digest":"`+digest+`"}`)
	}
	w.writeManifest(`,"extensions":{` + strings.Join(records, ",") + `}`)
}

// socketFS fakes Lstat of named paths: the box's paths are too long for a socket on the Mac, and a test is not root.
type socketFS struct {
	sys.FS
	socks map[string]fakeSocket
}

type fakeSocket struct {
	mode     fs.FileMode
	uid, gid int
	dir      bool
}

func (f socketFS) Lstat(path string) (fs.FileInfo, error) {
	if s, ok := f.socks[path]; ok {
		return socketInfo{name: filepath.Base(path), s: s}, nil
	}
	return f.FS.Lstat(path)
}

type socketInfo struct {
	name string
	s    fakeSocket
}

func (i socketInfo) Name() string { return i.name }
func (i socketInfo) Size() int64  { return 0 }
func (i socketInfo) Mode() fs.FileMode {
	if i.s.dir {
		return fs.ModeDir | i.s.mode
	}
	return fs.ModeSocket | i.s.mode
}
func (i socketInfo) ModTime() time.Time { return time.Time{} }
func (i socketInfo) IsDir() bool        { return i.s.dir }
func (i socketInfo) Sys() any           { return &syscall.Stat_t{Uid: uint32(i.s.uid), Gid: uint32(i.s.gid)} }

// Per provided contract: socket unit, folder 0750, socket 0660, and (as root) one GET /health.
func TestTheDoctorChecksEachProvidedContractsSocket(t *testing.T) {
	const srv, unit = "extension host-srv", "abox-host-srv-repo-host-1.socket"
	const folder, socket = "/run/abox-svc/repo-host-1", "/run/abox-svc/repo-host-1/host-srv.sock"
	answers503 := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	answers401 := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"no credential","kind":"auth"}`))
	})
	away := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"no answer from its host","kind":"transient"}`))
	})
	type fixture struct {
		installed  bool   // the install's own check
		state      string // the socket unit's (is-active)
		group      bool   // the box names the group
		folderMode fs.FileMode
		sockMode   fs.FileMode
		sockGID    int
		serve      http.Handler
		members    string // the group's, as getent lists them
		refused    string // the provider whose credential row failed with the code host's refusal
		away       string // the provider whose credential row says that its host is away
	}
	healthy := fixture{state: "active", group: true, folderMode: 0o750, sockMode: 0o660, sockGID: 998, serve: &contracttest.RepoHostFake{},
		members: "abox"}
	for _, c := range []struct {
		name   string
		root   bool
		change func(f *fixture)
		want   func(root string) []Check
		dialed bool
	}{
		{"healthy", true, func(*fixture) {}, func(root string) []Check {
			return []Check{ok(srv, "provides repo-host@1: "+root+socket+" is root's and abox-repo-host-1's, mode 0660, and answers /health")}
		}, true},
		{"a member not abox's", true, func(f *fixture) { f.members = "abox,bob" }, func(root string) []Check {
			return []Check{warn(srv, "provides repo-host@1: "+root+socket+" answers /health, but the group abox-repo-host-1 holds bob, "+
				"not an account of abox's. Each member can read the providers' sockets. Run sudo gpasswd -d bob abox-repo-host-1 to remove it")}
		}, true},
		{"the socket unit is not listening", true, func(f *fixture) { f.state = "inactive" }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+unit+" is inactive. Run sudo systemctl status "+unit+" to see why")}
		}, false},
		{"no group", true, func(f *fixture) { f.group = false }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: the group abox-repo-host-1 is missing. Run sudo abox config sync to create it")}
		}, false},
		{"a folder any account lists", true, func(f *fixture) { f.folderMode = 0o755 }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+folder+" belongs to uid 0 and gid 998 with mode 0755, not to root and abox-repo-host-1 with mode 0750. Run sudo abox config sync to create it again")}
		}, false},
		{"a socket of another group", true, func(f *fixture) { f.sockGID = 0 }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" belongs to uid 0 and gid 0 with mode 0660, not to root and abox-repo-host-1 with mode 0660. Run sudo systemctl restart "+unit+" to create it again")}
		}, false},
		{"no answer", true, func(f *fixture) { f.serve = nil }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" does not answer /health (no answer). Run sudo systemctl status abox-host-srv-serve.service to see why")}
		}, true},
		{"an answer that is no health", true, func(f *fixture) { f.serve = answers503 }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" does not answer /health (HTTP 503). Run sudo systemctl status abox-host-srv-serve.service to see why")}
		}, true},
		{"its host away", true, func(f *fixture) { f.serve = away }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" does not answer /health (HTTP 503). Run sudo systemctl status abox-host-srv-serve.service to see why")}
		}, true},
		{"its host away, said on the credential's row", true, func(f *fixture) { f.serve, f.away = away, "host-srv" }, func(root string) []Check {
			return []Check{warn(srv, "provides repo-host@1: "+root+socket+" listens, but its host is not available (HTTP 503). See the host-srv credential row")}
		}, true},
		{"a wrong answer while its host is away", true, func(f *fixture) { f.serve, f.away = answers503, "host-srv" }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" does not answer /health (HTTP 503). Run sudo systemctl status abox-host-srv-serve.service to see why")}
		}, true},
		{"no answer while its host is away", true, func(f *fixture) { f.serve, f.away = nil, "host-srv" }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" does not answer /health (no answer). Run sudo systemctl status abox-host-srv-serve.service to see why")}
		}, true},
		{"its host away after an install", true, func(f *fixture) { f.serve, f.installed = away, true }, func(root string) []Check {
			return []Check{warn(srv, "provides repo-host@1: "+root+socket+" listens, but its host is not available (HTTP 503: no answer from its host). Run sudo abox doctor to check it again")}
		}, true},
		{"no health after an install", true, func(f *fixture) { f.serve, f.installed = answers503, true }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" does not answer /health (HTTP 503). Run sudo systemctl status abox-host-srv-serve.service to see why")}
		}, true},
		// the credential's refusal is said once, on its row
		{"the credential's refusal, said on its row", true, func(f *fixture) { f.serve, f.refused = answers401, "host-srv" }, func(root string) []Check {
			return []Check{ok(srv, "provides repo-host@1: "+root+socket+" listens. Its /health returns the credential's refusal (see the host-srv credential row)")}
		}, true},
		{"a refusal no credential row said", true, func(f *fixture) { f.serve = answers401 }, func(root string) []Check {
			return []Check{fail(srv, "provides repo-host@1: "+root+socket+" does not answer /health (HTTP 401). Run sudo systemctl status abox-host-srv-serve.service to see why")}
		}, true},
		// an unprivileged doctor dials nothing
		{"an unprivileged doctor", false, func(*fixture) {}, func(root string) []Check {
			return []Check{warn(srv, "provides repo-host@1: "+unit+" listens. Run sudo abox doctor to check "+root+socket+" and its /health")}
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newDoctorWorld(t)
			f := healthy
			c.change(&f)
			w.installContracts("host-srv")
			w.run.On("systemctl", "is-active", unit).Prints(f.state + "\n")
			if f.group {
				w.groupLines = map[string]string{"abox-repo-host-1": "abox-repo-host-1:x:998:" + f.members}
			}
			short := filepath.Join(contracttest.ShortDir(t), "h.sock")
			if f.serve != nil {
				contracttest.Serve(t, short, f.serve)
			}
			var dialed []string
			w.newDoctorAs(c.root)
			w.d.credRefused, w.d.awayFrom, w.d.opt.AfterInstall = f.refused, f.away, f.installed
			w.d.opt.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialed = append(dialed, strings.TrimPrefix(addr, w.p.Root))
				if addr != w.p.Root+socket {
					return nil, fmt.Errorf("no socket %s", addr)
				}
				return (&net.Dialer{}).DialContext(ctx, network, short)
			}
			w.d.s.FS = socketFS{FS: w.d.s.FS, socks: map[string]fakeSocket{
				w.p.Root + folder: {mode: f.folderMode, gid: 998, dir: true},
				w.p.Root + socket: {mode: f.sockMode, gid: f.sockGID}}}
			wantChecks(t, w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks, c.want(w.p.Root)...)
			if want := []string{socket}; c.dialed != (len(dialed) > 0) || c.dialed && strings.Join(dialed, " ") != socket {
				t.Errorf("dialed %q, want %v", dialed, want)
			}
		})
	}
}

// A URL provider's contract is one GET URL/health, asked by any doctor.
func TestTheDoctorAsksAURLProvidersHealthOnItsURL(t *testing.T) {
	const srv = "extension url-srv"
	code := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			code = http.StatusNotFound
		}
		w.WriteHeader(code)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	contractExts["url-srv"] = `{"id": "url-srv", "version": "1.0.0", "name": "Memory's stand-in", "description": "Serves memory@1 on a URL.",
  "options": {"port": {"type": "number", "format": "port", "default": ` + u.Port() + `, "description": "Its port."}},
  "services": {"up": {"run": ["/bin/true"], "type": "oneshot"}},
  "provides": {"memory@1": {"service": "up", "url": "http://127.0.0.1:{{options.port}}"}}}`
	t.Cleanup(func() { delete(contractExts, "url-srv") })
	for _, c := range []struct {
		name string
		root bool
		set  func()
		want Check
	}{
		{"healthy, as root", true, func() {}, ok(srv, "provides memory@1: "+server.URL+" answers /health")},
		{"healthy, unprivileged", false, func() {}, ok(srv, "provides memory@1: "+server.URL+" answers /health")},
		{"an answer that is no health", true, func() { code = http.StatusServiceUnavailable },
			fail(srv, "provides memory@1: "+server.URL+" does not answer /health (HTTP 503). Run sudo systemctl status abox-url-srv-up.service to see why")},
		{"no answer", true, server.Close,
			fail(srv, "provides memory@1: "+server.URL+" does not answer /health (no answer). Run sudo systemctl status abox-url-srv-up.service to see why")},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.set()
			w := newDoctorWorld(t)
			w.installContracts("url-srv")
			w.newDoctorAs(c.root)
			w.d.s.HTTP = sys.NetHTTP{}
			var got []Check
			for _, check := range w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks {
				if check.Name == srv {
					got = append(got, check)
				}
			}
			wantChecks(t, got, c.want)
			for _, call := range w.run.Calls() {
				if strings.Contains(call, ".socket") {
					t.Errorf("a socket asked: %s", call)
				}
			}
		})
	}
}
