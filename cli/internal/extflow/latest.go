package extflow

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `ext update --check` records the newest version tag of each outside extension on one in its source; the list shows
// it without the network.

// LatestOf is the version of s's recorded newest tag when it is above the recorded ref, or "".
func LatestOf(s *ext.Source) string {
	if s == nil || s.Latest == "" || ext.NewerTag(s.Ref, []string{s.Latest}) == "" {
		return ""
	}
	return ext.TagVersion(s.Latest)
}

// StateWord is State with the recorded newer version: "installed, 1.3.0 available".
func (x Entry) StateWord() string {
	if x.Latest != "" {
		return x.State() + ", " + x.Latest + " available"
	}
	return x.State()
}

// Checked is one extension's check: Tag the recorded version tag, Latest the newest the remote has (Tag itself when
// none is above it), Problem why the tags could not be read or recorded.
type Checked struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Tag     string `json:"tag"`
	Latest  string `json:"latest,omitempty"`
	Newer   string `json:"newer,omitempty"` // Latest's version when it is above Tag
	Problem string `json:"problem,omitempty"`
}

// Line is the check's line for x: "ID VERSION: NEWER available, run sudo abox ext update ID".
func (x Checked) Line() string {
	switch {
	case x.Problem != "":
		return fmt.Sprintf("%s %s: the tags could not be read: %s", x.ID, x.Version, x.Problem)
	case x.Newer != "":
		return fmt.Sprintf("%s %s: %s available, run sudo abox ext update %s", x.ID, x.Version, x.Newer, x.ID)
	}
	return fmt.Sprintf("%s %s: at the newest tag %s", x.ID, x.Version, x.Tag)
}

// RecordLatest writes latest and the time of the check into id's source record: the check's only write.
func RecordLatest(fsys sys.FS, catalog, id, latest string, at time.Time) error {
	file := filepath.Join(catalog, id, ext.SourceFile)
	data, err := fsys.ReadFile(file)
	if err != nil {
		return fmt.Errorf("could not read %s: %w", file, err)
	}
	src, err := ext.ParseSource(data)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	src.Latest, src.CheckedAt = latest, at.UTC().Format(time.RFC3339)
	return writeSource(fsys, file, src)
}
