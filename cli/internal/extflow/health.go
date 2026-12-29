package extflow

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// health: GET /health on each provided contract's endpoint, one line: ok, else each failure's detail. A contract whose
// provider unit is idle (idle: the units at rest, apply.IdleOnUse) is not asked, which would start it.
func (v *View) health(ctx context.Context, web sys.HTTP, m *ext.Manifest, options map[string]any, idle map[string]bool) *Health {
	out := &Health{OK: true, Idle: true}
	var checks, details []string
	keys := slices.Sorted(maps.Keys(m.Provides))
	for _, k := range keys {
		h := v.contractHealth(ctx, web, m, k, options, idle[m.ProviderUnit(k)])
		checks, out.Idle = append(checks, h.Check), out.Idle && h.Idle
		if !h.OK {
			out.OK = false
			if len(keys) > 1 {
				h.Detail = h.Check + ": " + h.Detail
			}
			details = append(details, h.Detail)
		}
	}
	out.Check, out.Detail = strings.Join(checks, ", "), strings.Join(details, "; ")
	if out.Idle = out.Idle && out.OK && len(keys) > 0; out.Idle {
		out.Detail = "not asked: " + apply.IdleWords
	}
	return out
}

// contractHealth: GET /health on m's endpoint for k: the provider's socket (as root: the socket is group abox-NAME's)
// or the URL provider's URL; at most healthWait, or the service's shorter timeout.
func (v *View) contractHealth(ctx context.Context, web sys.HTTP, m *ext.Manifest, k string, options map[string]any, idle bool) *Health {
	wait := healthWait
	if t := m.HealthWait(k); t > 0 && time.Duration(t)*time.Second < wait {
		wait = time.Duration(t) * time.Second
	}
	if !m.Socketed(k) {
		url, err := m.ProvideURL(k, options)
		if err != nil {
			return &Health{Check: "GET /health on provides." + k + ".url", Detail: err.Error()}
		}
		ok, why := sys.AskHealth(ctx, web, url, wait)
		return &Health{Check: "GET " + url + "/health", OK: ok, Detail: why}
	}
	sock := v.P.Root + ext.SvcSocket(m.ID, k)
	check := "GET /health on " + sock
	if idle {
		return idleHealth(check)
	}
	hctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if ok, why := engine.AskSocketHealth(hctx, healthDial, sock); !ok {
		return &Health{Check: check, Detail: why}
	}
	return &Health{Check: check, OK: true}
}

// idleHealth: the check of a contract whose provider unit rests, said and not asked (asking would start it).
func idleHealth(check string) *Health {
	return &Health{Check: check, OK: true, Idle: true}
}
