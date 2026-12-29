package diag

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// The outside extensions: one line per finding for each catalog entry, then the trees staged long ago.

// stagedStale: a stage removes trees older than an hour, so one older than a day was left by a stage no other followed.
const stagedStale = 24 * time.Hour

type outsideView struct {
	catalog string
	entries []ext.OutsideEntry
	records ext.State
}

func (d *Doctor) outsideView() outsideView {
	v := outsideView{catalog: box.OutsideCatalog(d.p), records: ext.State{}}
	_, v.entries = apply.CatalogWithOutside(d.s.FS, d.p.Tree, d.p)
	m := d.manifestInfo()
	if !m.exists || !m.read {
		return v
	}
	if records, err := ext.StateOf(&m.in); err == nil {
		v.records = records
	}
	return v
}

func (d *Doctor) checkOutside() {
	v := d.outsideView()
	seen := map[string]bool{}
	for _, e := range v.entries {
		seen[e.ID] = true
		name := "outside extension " + e.ID
		found := false
		for _, problem := range e.Problems {
			d.fail(name, strings.TrimPrefix(problem, "extension "+e.ID+": "))
			found = true
		}
		rec, recorded := v.records[e.ID]
		if recorded && rec.Status == ext.StatusFailed {
			d.fail(name, "its last apply failed before it ended. Run sudo abox config sync to apply it again")
			found = true
		}
		if recorded && e.Source != nil && rec.Digest != "" && rec.Digest != e.Source.Digest {
			d.warn(name, fmt.Sprintf("its tree (%s) is not the one installed (%s). Run sudo abox config sync to install it", e.Source.Digest, rec.Digest))
			found = true
		}
		// its services carry abox's sandbox in their own text, written from the manifest at every apply
		services := 0
		for _, u := range rec.All().Units {
			if strings.HasSuffix(u, ".service") {
				services++
			}
		}
		if recorded && rec.Origin == ext.OriginOutside {
			// an account or group of its namespace it did not make would run its units
			present := ext.NamespaceAccounts(d.s.FS.ReadFile, d.p.Root, e.ID)
			for _, problem := range ext.AccountProblems(e.ID, present, ext.AccountsOwned(&rec, nil)) {
				d.fail(name, problem)
				found = true
			}
			// a folder of its namespace it did not make would be shared by its hooks and units
			folders := ext.PresentFolders(d.s.FS.Lstat, d.p.Root, e.ID)
			unitText := func(u string) string {
				data, _ := d.s.FS.ReadFile(filepath.Join(d.p.Systemd, u))
				return string(data)
			}
			for _, problem := range ext.FolderProblems(e.ID, folders, ext.FoldersOwned(e.ID, &rec, folders, unitText)) {
				d.fail(name, problem)
				found = true
			}
		}
		if e.Manifest != nil {
			for _, w := range e.Manifest.Warnings {
				d.warn(name, w)
				found = true
			}
		}
		if found || e.Manifest == nil {
			continue
		}
		detail := e.Manifest.Version + ", as approved"
		if s := e.Source; s != nil {
			detail += " (" + strings.TrimSpace(s.Kind+" "+s.Location+" "+s.Ref) + ")"
		}
		switch {
		case !recorded:
			detail += ", not installed"
		case services == 1:
			detail += ", 1 service in its sandbox"
		case services > 1:
			detail += fmt.Sprintf(", %d services in its sandbox", services)
		}
		d.ok(name, detail)
	}
	for _, id := range v.records.IDs() {
		if v.records[id].Origin == ext.OriginOutside && !seen[id] {
			d.fail("outside extension "+id, "recorded as installed, but "+filepath.Join(v.catalog, id)+
				" is gone. Add it again with sudo abox ext add --from SOURCE")
		}
	}
	d.checkStaged(v.catalog)
}

// checkStaged warns of trees staged more than a day ago; the doctor never removes them.
func (d *Doctor) checkStaged(catalog string) {
	if catalog == "" {
		return
	}
	staged := filepath.Join(catalog, ext.StagedDir)
	entries, err := d.s.FS.ReadDir(staged)
	if err != nil {
		return
	}
	var old []string
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.Name() != ext.PrevDir && d.s.Now().Sub(info.ModTime()) > stagedStale {
			old = append(old, e.Name())
		}
	}
	if len(old) == 0 {
		return
	}
	sort.Strings(old)
	word := "trees"
	if len(old) == 1 {
		word = "tree"
	}
	d.warn("outside extensions", fmt.Sprintf("%s holds %d %s staged more than a day ago and never added (%s). The next sudo abox ext add --from removes them",
		staged, len(old), word, strings.Join(old, " ")))
}
