package proxy

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// What the proxy says of its requests, for a drawing of the box: which secret went to which host, and how often
// in each of the last minutes. A name, a host and a count: never a value, a path, a method or who asked.
const (
	requestsKept = 10 * time.Minute
	requestsMax  = 50
	// requestsPause: many requests at once are one write.
	requestsPause = time.Second
	requestsMode  = 0o644
	// requestsLook: with no new request, how often the old ones are looked for.
	requestsLook = time.Minute
)

type requestRow struct {
	Secret string `json:"secret"`
	Host   string `json:"host"`
	Minute string `json:"minute"`
	Count  int    `json:"count"`
}

type requests struct {
	mu      sync.Mutex
	rows    []requestRow
	waiting bool
	look    time.Duration
	old     *time.Timer // the next look at what is too old by now
	now     func() time.Time
	write   func([]byte)
}

// requestsIn writes to dir (the unit's runtime directory, gone when it stops): empty first, so the proxy is known to be
// there. Nil without a directory. A write that fails is left: a drawing is not worth a request.
func requestsIn(files sys.FS, dir string, now func() time.Time) *requests {
	if dir == "" {
		return nil
	}
	r := &requests{now: now, look: requestsLook, write: func(data []byte) { _ = files.WriteFile(filepath.Join(dir, box.ProxyRequestsName), data, requestsMode) }}
	r.flush()
	return r
}

func (r *requests) add(secret, host string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	minute := r.now().UTC().Truncate(time.Minute).Format(time.RFC3339)
	i := slices.IndexFunc(r.rows, func(x requestRow) bool { return x.Secret == secret && x.Host == host && x.Minute == minute })
	if i < 0 {
		r.rows = append(r.rows, requestRow{Secret: secret, Host: host, Minute: minute})
		i = len(r.rows) - 1
	}
	r.rows[i].Count++
	if !r.waiting {
		r.waiting = true
		time.AfterFunc(requestsPause, r.flush)
	}
}

func (r *requests) flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waiting = false
	if r.old != nil {
		r.old.Stop()
		r.old = nil
	}
	from := r.now().UTC().Add(-requestsKept).Format(time.RFC3339)
	r.rows = slices.DeleteFunc(r.rows, func(x requestRow) bool { return x.Minute < from })
	if over := len(r.rows) - requestsMax; over > 0 {
		r.rows = slices.Delete(r.rows, 0, over)
	}
	if len(r.rows) > 0 {
		r.old = time.AfterFunc(r.look, r.flush)
	}
	data, err := json.Marshal(struct {
		Requests []requestRow `json:"requests"`
	}{append([]requestRow{}, r.rows...)})
	if err == nil {
		r.write(append(data, '\n'))
	}
}
