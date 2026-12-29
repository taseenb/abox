package ext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"path"
	"slices"
	"strings"
)

// `abox ext preview`'s pure part: the box's frame (PreviewPageCSP and PreviewSandbox, held equal to the box's sources
// by a test), the host page that frames the page and brokers its calls (authoring/preview), the page kit's files the
// client carries (authoring/kit, copied from web/public/kit by scripts/dev/kit.mjs, held equal by a test), and the
// --answers file.

const (
	// PreviewPageCSP: the box's header on a page's files (runner/src/web/http.ts, PAGE_CSP).
	PreviewPageCSP = "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'none'; form-action 'none'; frame-ancestors 'self'; base-uri 'none'"
	// PreviewSandbox and PreviewReferrer: the UI's page frame's (web/src/views/settings-page.tsx).
	PreviewSandbox  = "allow-scripts allow-forms"
	PreviewReferrer = "no-referrer"
	// PreviewHostCSP: the host page's own: its script, the kit's styles, a fetch to the preview server, a frame from it.
	PreviewHostCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
	// PreviewHandoff: why the preview refuses a hand-off.
	PreviewHandoff = "a hand-off needs a box: abox -b BOX ext dev DIR"
	// PreviewAnswersMax: the --answers file's size at most.
	PreviewAnswersMax = 1 << 20
)

// PreviewKitFiles: the page kit's files, served at /kit/NAME.
var PreviewKitFiles = []string{"abox.js", "abox.css", "icons.css", "tokens.css"}

// previewTypes: the box's content types for a page's files (runner/src/web/static.ts); a stripped .ts is JavaScript.
var previewTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".ts":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
	".json": "application/json; charset=utf-8",
	".txt":  "text/plain; charset=utf-8",
}

// PreviewType: the content type of a page or kit file name.
func PreviewType(name string) string {
	if t, ok := previewTypes[path.Ext(name)]; ok {
		return t
	}
	return "application/octet-stream"
}

// PreviewHost: the host page for m: its page framed at /x/ID/ with the box's sandbox and referrer policy.
func PreviewHost(m *Manifest) []byte {
	return []byte(strings.NewReplacer("__NAME__", html.EscapeString(m.Name), "__ID__", m.ID,
		"__SANDBOX__", PreviewSandbox, "__REFERRER__", PreviewReferrer).Replace(string(mustAuthoring("authoring/preview/host.html"))))
}

// PreviewHostScript: the host page's script, its broker.
func PreviewHostScript() []byte { return mustAuthoring("authoring/preview/host.js") }

// PreviewKit: the kit's file name, the web's own copy.
func PreviewKit(name string) ([]byte, bool) {
	if !slices.Contains(PreviewKitFiles, name) {
		return nil, false
	}
	return mustAuthoring("authoring/kit/" + name), true
}

func mustAuthoring(name string) []byte {
	data, err := authoring.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return data
}

// PreviewAnswers: the --answers file's table, a read's name to its answer (any JSON).
func PreviewAnswers(data []byte) (map[string]json.RawMessage, error) {
	var answers map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&answers); err != nil || answers == nil {
		return nil, fmt.Errorf(`it is not a JSON object of a read's name to its answer, such as {"ext.status": {...}}`)
	}
	for name := range answers {
		if !IsOpName(name) {
			return nil, fmt.Errorf("%q is not an operation's name (such as ext.status)", name)
		}
	}
	return answers, nil
}
