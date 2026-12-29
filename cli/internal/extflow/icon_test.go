package extflow_test

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
)

// The consent names the icon and carries it as a data URL for the web's consent; the CLI draws its line.
func TestTheConsentCarriesTheIcon(t *testing.T) {
	icon := ext.PlaceholderIcon()
	files := map[string][]byte{
		ext.ManifestFile: []byte(`{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d", "icon": "art/icon.png"}`),
		"art/icon.png":   icon,
	}
	m, problems := ext.LoadOutside(ext.FilesReader("/x/hello", files), "/x/hello", nil)
	if problems != nil {
		t.Fatal(problems)
	}
	c := extflow.ConsentOf(m, files, extflow.ConsentSource{Kind: "dir", Location: "hello"}, "", nil, nil)
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(icon)
	if i := c.Icon; i == nil || i.Path != "art/icon.png" || i.Bytes != int64(len(icon)) || i.Data != want {
		t.Fatalf("icon: %+v", c.Icon)
	}
	var out bytes.Buffer
	extflow.DrawConsent(&out, c)
	if !strings.Contains(out.String(), "Icon     art/icon.png (256 × 256, ") || strings.Contains(out.String(), "base64") {
		t.Errorf("the icon's line:\n%s", out.String())
	}
	if bare := extflow.ConsentOf(&ext.Manifest{ID: "bare", Version: "1.0.0"}, nil, extflow.ConsentSource{Kind: "dir", Location: "bare"}, "", nil, nil); bare.Icon != nil {
		t.Errorf("no icon, no line: %+v", bare.Icon)
	}
}
