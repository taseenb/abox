package hostcall

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// Catalog is the box's harness catalog: the active harness's `catalog` export, asked through the Host, installed or not
// (needed before any service runs). The core holds no catalog logic. An offline answer is kept across commands for
// root; the request holds the harness's admin configuration, so a change asks again.
type Catalog struct {
	*Host
	Ctx context.Context
	// Harness: harness asked's id ("" the default; "" back: none), its admin configuration text and env_prefixes; nil
	// asks nothing.
	Harness func(asked string) (id, config string, prefixes []string)
}

// New: the catalog of tree src; the caller sets Harness.
func New(ctx context.Context, s sys.Session, p box.Paths, src string) *Catalog {
	return &Catalog{Host: &Host{Runner: s.Runner, FS: s.FS, Getenv: s.Getenv, Tree: src, P: p}, Ctx: ctx}
}

// Bounds: an offline and an online question's whole run.
const (
	OfflineLimit = 70 * time.Second
	OnlineLimit  = 35 * time.Second
)

var testSettings = []string{"BIN_PATH", "STUB_LOG", "STUB_FIXTURES", "STUB_SETTLE", "STUB_FAIL", "STUB_PEERS"}

// Ask: the answer to q of its harness (q.Harness; the default); false with no such harness or no answer.
func (c *Catalog) Ask(q box.CatalogQuery) (*box.HarnessCatalog, bool) {
	if c == nil || c.Harness == nil {
		return nil, false
	}
	id, config, prefixes := c.Harness(q.Harness)
	if id == "" {
		return nil, false
	}
	req, err := json.Marshal(struct {
		box.CatalogQuery
		Config string `json:"config,omitempty"`
		Tmp    string `json:"tmp"`
	}{q, config, c.tmp()})
	if err != nil {
		return nil, false
	}
	// the test build hands its stubs' settings to the export; they decide its answer
	var env []string
	if testhooks.Test(c.Getenv) {
		seen := map[string]bool{}
		for _, p := range prefixes {
			if p == "" {
				continue
			}
			names := []string{}
			for _, s := range testSettings {
				names = append(names, p+s)
			}
			for _, kv := range os.Environ() {
				if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, p) {
					names = append(names, name)
				}
			}
			for _, name := range names {
				if v := c.Getenv(name); v != "" && !seen[name] {
					seen[name] = true
					env = append(env, name+"="+v)
				}
			}
		}
	}
	call := Call{Ext: id, Export: "catalog", Request: req, Timeout: OfflineLimit, Network: q.Online, Env: env,
		Key: strings.Join(env, "\n")}
	if q.Online {
		call.Timeout = OnlineLimit
	} else {
		call.Keep = keepable
	}
	out, err := c.one(call)
	if err != nil {
		return nil, false
	}
	got, err := box.ParseHarnessCatalog(out)
	if err != nil {
		return nil, false
	}
	return got, true
}

// lockPoll: how often a question waiting for another's run tries the lock.
const lockPoll = 50 * time.Millisecond

var errCatalogBusy = errors.New("another catalog question is still running")

// one: call's answer, run at most one at a time for root: the admin helper answers each web request in a process of its
// own, and each question may start the harness's own servers. An answer already known waits for nothing; a wait is
// bounded by one question's run. Another caller runs it at once (its own process's questions run one at a time already).
func (c *Catalog) one(call Call) (json.RawMessage, error) {
	dir := c.exportsDir()
	if dir == "" {
		return c.Call(c.Ctx, call)
	}
	if out, ok := c.known(call); ok {
		return out, nil
	}
	ctx := c.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(call.Timeout + sandboxGrace)
	for {
		lock, held, err := sys.TryLock(filepath.Join(dir, "catalog-"+call.Ext+".lock"))
		if err != nil {
			return nil, err
		}
		if held {
			defer lock.Release()
			return c.Call(ctx, call)
		}
		if time.Now().After(deadline) {
			return nil, errCatalogBusy
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// known: the answer Call gives without running the export (in memory, the command's shared cache or kept for root).
func (h *Host) known(c Call) (json.RawMessage, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := h.digest(c)
	if out, ok := h.memo[key]; ok {
		return out, true
	}
	if out, ok := h.cached(key); ok {
		return out, true
	}
	if c.Keep != nil {
		return h.keptAnswer(keptID(c), key)
	}
	return nil, false
}

// keepable: a catalog listing a provider (none means the harness was not ready).
func keepable(out json.RawMessage) bool {
	got, err := box.ParseHarnessCatalog(out)
	return err == nil && len(got.Providers) > 0
}

// Clone: a copy sharing nothing, its answers included.
func (c *Catalog) Clone() *Catalog {
	return &Catalog{Host: c.Host.Clone(), Ctx: c.Ctx, Harness: c.Harness}
}
