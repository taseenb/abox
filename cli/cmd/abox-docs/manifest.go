package main

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
)

func manifestPage() string {
	ref := string(ext.ManifestReference(""))
	_, body, _ := strings.Cut(ref, "\n\n")
	return frontmatter("extension.json, key by key", "Every key of an extension's manifest, from the schema abox checks.") + body
}
