package life

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Export writes DIR/abox-export.json (0600, DIR 0700) atomically, never through a link at its name.
func Export(s sys.Session, p box.Paths, adminConfig, dir string, validate func(path string) (any, []string)) (string, error) {
	if info, err := s.FS.Stat(adminConfig); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("no admin configuration at %s. Run the installer first", adminConfig)
	}
	config, lines := validate(adminConfig)
	if lines != nil {
		fmt.Fprintln(s.Err, strings.Join(lines, "\n"))
		return "", fmt.Errorf("%s is not valid. Run abox config validate", adminConfig)
	}
	raw, err := s.FS.ReadFile(p.Instance)
	if err != nil {
		return "", fmt.Errorf("cannot read the instance manifest %s: %w", p.Instance, err)
	}
	instance, err := box.ReadInstance(raw)
	if err != nil {
		return "", fmt.Errorf("the instance manifest %s does not read: %v", p.Instance, err)
	}
	version := "unknown"
	if v, err := s.FS.ReadFile(filepath.Join(p.Tree, "VERSION")); err == nil {
		version = strings.TrimRight(string(v), "\n")
	}
	doc, err := box.ExportDoc(config, instance, version, s.Now().UTC().Format("2006-01-02T15:04:05Z"))
	if err != nil {
		return "", err
	}
	if err := s.FS.EnsureDir(dir, 0o700); err != nil {
		return "", fmt.Errorf("cannot make %s: %w", dir, err)
	}
	out := dir + "/abox-export.json"
	if err := s.FS.WriteFile(out, box.Format(doc), 0o600); err != nil {
		return "", fmt.Errorf("cannot write %s: %w", out, err)
	}
	return out, nil
}
