package extflow

import (
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
)

// ConsentIcon: the tree's icon (ext.IconRule), the one file that is not text: the consent names it and never lists it
// among the others. Data: the icon as the web's consent draws it (ext.IconURL).
type ConsentIcon struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Data  string `json:"data,omitempty"`
}

// iconOf: m's icon in files, nil without one.
func iconOf(m *ext.Manifest, files map[string][]byte) *ConsentIcon {
	data, ok := files[m.Icon]
	if m.Icon == "" || !ok {
		return nil
	}
	return &ConsentIcon{Path: m.Icon, Bytes: int64(len(data)), Data: ext.IconURL(data)}
}

func drawIcon(w io.Writer, c *Consent) {
	if i := c.Icon; i != nil {
		fmt.Fprintf(w, "%-*s%s (%d × %d, %s)\n", keyWidth, "Icon", render.Line(i.Path), ext.IconSide, ext.IconSide, size(i.Bytes))
	}
}
