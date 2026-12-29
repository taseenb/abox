package hostcall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// KindExports answers, and answers a call says to keep, kept across commands for root (Host.ExportsDir).

func (h *Host) euid() int {
	if h.Euid != nil {
		return h.Euid()
	}
	return os.Geteuid()
}

// exportsDir: ExportsDir for root, made 0700 when missing below an existing folder; "" unless root's own 0700 folder.
func (h *Host) exportsDir() string {
	dir := h.ExportsDir
	if dir == "" || h.euid() != 0 {
		return ""
	}
	if _, err := h.FS.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		if parent, err := h.FS.Lstat(filepath.Dir(dir)); err != nil || !parent.IsDir() {
			return ""
		}
		if err := h.FS.EnsureDir(dir, 0o700); err != nil {
			return ""
		}
	}
	if !h.ownDir(dir, 0) {
		return ""
	}
	return dir
}

const exportsMax = 1 << 20

func exportsFile(dir, id, key string) string { return filepath.Join(dir, id+"."+key+".json") }

func (h *Host) keptExports(id, key string) (json.RawMessage, bool) {
	dir := h.exportsDir()
	if dir == "" || strings.ContainsAny(id, "/.") {
		return nil, false
	}
	data, err := h.FS.ReadFileLimit(exportsFile(dir, id, key), exportsMax)
	var names []string
	if err != nil || json.Unmarshal(data, &names) != nil || names == nil {
		return nil, false
	}
	return data, true
}

func (h *Host) keepExports(id, key string, out json.RawMessage) {
	var names []string
	if len(out) > exportsMax || json.Unmarshal(out, &names) != nil {
		return
	}
	h.keep(id, key, out)
}

// keptMax: the most a kept answer holds (the model list is the largest).
const keptMax = 16 << 20

// keptID: the kept answer's name for its question, independent of the digest's other inputs, so a newer answer replaces
// it.
func keptID(c Call) string {
	s := sha256.Sum256(append([]byte(c.Export+"\x00"), c.Request...))
	return c.Ext + "-" + hex.EncodeToString(s[:8])
}

func (h *Host) keptAnswer(id, key string) (json.RawMessage, bool) {
	dir := h.exportsDir()
	if dir == "" || strings.ContainsAny(id, "/.") {
		return nil, false
	}
	data, err := h.FS.ReadFileLimit(exportsFile(dir, id, key), keptMax)
	if err != nil || len(data) == 0 || !json.Valid(data) {
		return nil, false
	}
	return data, true
}

func (h *Host) keepAnswer(id, key string, out json.RawMessage) {
	if len(out) <= keptMax && json.Valid(out) {
		h.keep(id, key, out)
	}
}

func (h *Host) keep(id, key string, out json.RawMessage) {
	dir := h.exportsDir()
	if dir == "" || strings.ContainsAny(id, "/.") {
		return
	}
	if h.FS.WriteFile(exportsFile(dir, id, key), out, 0o600) != nil {
		return
	}
	entries, err := h.FS.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if name := e.Name(); strings.HasPrefix(name, id+".") && strings.HasSuffix(name, ".json") && filepath.Join(dir, name) != exportsFile(dir, id, key) {
			_ = h.FS.Remove(filepath.Join(dir, name))
		}
	}
}
