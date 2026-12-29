package ext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// The manifest's reference: every key from the schema's walk, with a whole example. The site's manifest page is it
// without a version; `abox skills export` writes it into the extension developer's skill (DeveloperReferences).

// DeveloperReferences: the extension developer skill's references made from this code, for an abox version: the
// manifest's reference, its JSON Schema and what `abox ext init` writes for InitExample (references/example/). The
// skill's hand-written files are cli/internal/skills/firstparty's.
func DeveloperReferences(version string) []AuthoringFile {
	files := []AuthoringFile{
		{Path: "references/manifest.md", Data: ManifestReference(version)},
		{Path: "references/schema.json", Data: Schema(version)},
	}
	example, err := InitExample.Files("example", version)
	if err != nil {
		panic(err) // the binary's own templates
	}
	for _, f := range example {
		f.Path = "references/example/" + f.Path
		files = append(files, f)
	}
	return files
}

const referenceExample = `{
  "$schema": "./extension.schema.json",
  "id": "my-tool",
  "version": "1.0.0",
  "name": "My tool",
  "description": "A tool for the agents, with a service on loopback.",
  "icon": "icon.png",
  "requires": ["docker"],
  "options": {
    "port": { "type": "number", "format": "port", "default": 18080, "description": "The port the service listens on." },
    "mode": { "type": "string", "enum": ["safe", "fast"], "default": "safe", "description": "How the service runs." },
    "limits": {
      "type": "object",
      "description": "The service's two limits.",
      "properties": {
        "soft": { "type": "number", "default": 100, "description": "Warn above it." },
        "hard": { "type": "number", "default": 200, "description": "Refuse above it." }
      },
      "required": ["soft"]
    }
  },
  "packages": { "apt": ["jq", "ripgrep"] },
  "files": [
    { "content": "mode = {{options.mode}}\n", "target": "/etc/abox/ext/my-tool/my-tool.conf", "mode": "0644", "render": true },
    {
      "url": {
        "amd64": "https://github.com/OWNER/my-tool/releases/download/v1.0.0/my-tool-linux-amd64",
        "arm64": "https://github.com/OWNER/my-tool/releases/download/v1.0.0/my-tool-linux-arm64"
      },
      "sha256": {
        "amd64": "0a6e5ae24e2b2c4a56f8b3c06e0b48a8f3b6c1f2a2d1f3e4b5c6d7e8f9a0b1c2",
        "arm64": "1b7f6bf35f3c3d5b67a9c4d17f1c59b9a4c7d2a3b3e2a4f5c6d7e8f9a0b1c2d3"
      },
      "target": "/opt/abox/tools/my-tool/1.0.0/my-tool",
      "mode": "0755"
    }
  ],
  "credentials": { "my_tool_token": { "generate": "hex32" } },
  "services": {
    "my-tool": {
      "run": ["/opt/abox/tools/my-tool/1.0.0/my-tool", "serve", "--port={{options.port}}", "--mode={{options.mode}}"],
      "network": true,
      "credentials": ["my_tool_token"]
    },
    "sweep": { "type": "oneshot" },
    "watch": { "run": ["/opt/abox/tools/my-tool/1.0.0/my-tool", "watch"], "as": "agents" }
  },
  "data": { "dirs": ["/var/lib/my-tool"], "backup": true, "restore": true },
  "checks": [{ "name": "ready", "timeout": 5 }],
  "agents": {
    "path": ["/opt/abox/tools/my-tool/1.0.0"],
    "env": { "MY_TOOL_URL": "http://127.0.0.1:{{options.port}}", "MY_TOOL_CACHE": "{{agents.home}}/.cache/my-tool" },
    "dirs": [".cache/my-tool"]
  },
  "repo": {
    "prepare": ["my-tool prepare"]
  },
  "web": { "ops": ["ext.status"] }
}
`

const referenceEntry = `import type { Check, Hook, Service } from "abox:ext";
import { cpSync } from "node:fs";

export const services: Record<string, Service> = {
  sweep(ctx) {
    ctx.log("sweeping /var/lib/my-tool");
  },
};

export const checks: Record<string, Check> = {
  async ready() {
    const answer = await fetch("http://127.0.0.1:18080/ready").catch(() => null);
    return answer?.ok ? true : "my-tool does not answer on 127.0.0.1:18080";
  },
};

export const backup: Hook = ({ args }) => cpSync("/var/lib/my-tool", args[0], { recursive: true });
export const restore: Hook = ({ args }) => cpSync(args[0], "/var/lib/my-tool", { recursive: true });
`

// ManifestReference: every manifest key from the schema's walk, for the developer skill (references/manifest.md) and,
// with no version, the site's manifest page.
func ManifestReference(version string) []byte {
	g := schemaWalk()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(referenceExample), &raw); err != nil {
		panic(err)
	}
	var b bytes.Buffer
	if version == "" {
		b.WriteString("# extension.json, key by key\n\n")
	} else {
		fmt.Fprintf(&b, "# extension.json, key by key (abox %s)\n\n", version)
	}
	b.WriteString("Every key of the manifest, from the schema abox checks (`abox ext schema` writes it as a JSON Schema). " +
		"A key's path names where it is: `files[].mode` is the mode of each item of `files`, `options.NAME` " +
		"each option, `option.` a key of every option. **required** marks a key its object must have; a key not " +
		"given is left out (no `null`). Every other key is refused. `abox ext validate` is the judge: it also checks " +
		"what a schema cannot (the names made of the id, the files the manifest names, abox's own names, the hooks " +
		"and Compose files as text).\n\n")
	b.WriteString("[A whole manifest with every section](#a-manifest-with-every-section) ends this page.\n\n")

	var scalars, sections []string
	for _, k := range topKeys(g) {
		if len(g.under(k)) == 0 && k != "options" { // options' keys are option's
			scalars = append(scalars, k)
		} else {
			sections = append(sections, k)
		}
	}
	b.WriteString("## The top level\n\n")
	b.WriteString(g.table(scalars))
	for _, k := range sections {
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", k, g.textOf(k))
		if ex, ok := raw[k]; ok {
			fmt.Fprintf(&b, "```json\n\"%s\": %s\n```\n\n", k, indentJSON(ex))
		}
		b.WriteString(g.table(append([]string{k}, g.under(k)...)))
		if k == "options" {
			fmt.Fprintf(&b, "## option\n\n`option`: %s Every key of `options.NAME` and "+
				"`option.properties.NAME`:\n\n", g.textOf("option"))
			b.WriteString(g.table(g.under("option")))
		}
	}
	b.WriteString("## A manifest with every section\n\n")
	b.WriteString("An outside extension with every section (its payload files left out). Most extensions need two or " +
		"three sections: `abox ext init DIR` writes the smallest one, and its flags add a service, a Compose project, " +
		"a contract's provider or a page.\n\n")
	fmt.Fprintf(&b, "```json\n%s```\n\n", referenceExample)
	b.WriteString("Its `main.ts`, the entry: abox's runner calls its export of the name of each declaration with no " +
		"command (`services.sweep`, the check `ready`, `data.backup` and `data.restore` set to true).\n\n")
	fmt.Fprintf(&b, "```ts\n%s```\n", referenceEntry)
	return b.Bytes()
}

func topKeys(g *schemaGen) []string {
	var out []string
	for _, p := range g.order {
		if !strings.ContainsAny(p, ".[") && p != "option" {
			out = append(out, p)
		}
	}
	return out
}

func (g *schemaGen) under(k string) []string {
	var out []string
	for _, p := range g.order {
		if strings.HasPrefix(p, k+".") || strings.HasPrefix(p, k+"[]") {
			if _, ok := schemaText[p]; ok {
				out = append(out, p)
			}
		}
	}
	return out
}

func (g *schemaGen) textOf(p string) string { return schemaText[p] }

func (g *schemaGen) table(paths []string) string {
	var b strings.Builder
	b.WriteString("| Key | Type | Rule | What |\n|---|---|---|---|\n")
	for _, p := range paths {
		req := ""
		if g.required[p] {
			req = " **required**"
		}
		fmt.Fprintf(&b, "| `%s`%s | %s | %s | %s |\n", p, req, typeLabel(g.types[p]), g.ruleOf(p), cell(schemaText[p]))
	}
	b.WriteString("\n")
	return b.String()
}

func (g *schemaGen) ruleOf(p string) string {
	var parts []string
	say := func(r schemaRule, of string) {
		switch {
		case r.pattern != nil:
			parts = append(parts, of+"matches `"+cell(r.pattern.String())+"`")
		case len(r.enum) > 0:
			parts = append(parts, of+"one of "+codeList(r.enum))
		}
		if r.keys != nil {
			parts = append(parts, "names match `"+cell(r.keys.String())+"`")
		}
		if len(r.fixedKeys) > 0 {
			parts = append(parts, "exactly "+codeList(r.fixedKeys))
		}
		if r.minLength > 0 {
			parts = append(parts, of+"not empty")
		}
		if r.minItems > 0 {
			parts = append(parts, fmt.Sprintf("at least %d", r.minItems))
		}
		if r.maxItems > 0 {
			parts = append(parts, fmt.Sprintf("at most %d", r.maxItems))
		}
		if r.bounds != nil {
			parts = append(parts, fmt.Sprintf("%d to %d", r.bounds[0], r.bounds[1]))
		}
	}
	say(schemaRules[p], "")
	say(schemaRules[p+"[]"], "each ")
	say(schemaRules[p+".NAME"], "each value ")
	return strings.Join(parts, "; ")
}

func typeLabel(t reflect.Type) string {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == nil:
		return ""
	case t == optionType:
		return "option"
	case t == rawType:
		return "any JSON value" // an inline content: the schema gives it no type
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int:
		return "integer"
	case reflect.Interface:
		return "any JSON value"
	case reflect.Struct:
		return "object"
	case reflect.Slice:
		return "list of " + plural(typeLabel(t.Elem()))
	case reflect.Map:
		return "object of " + plural(typeLabel(t.Elem())) + " by name"
	}
	return t.String()
}

func plural(s string) string {
	switch s {
	case "any JSON value":
		return "JSON values"
	case "option":
		return "options"
	}
	return s + "s"
}

func codeList(s []string) string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = "`" + v + "`"
	}
	return strings.Join(out, ", ")
}

// cell keeps a text inside its table cell: a | would end the cell.
func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func indentJSON(raw json.RawMessage) string {
	var b bytes.Buffer
	if err := json.Indent(&b, raw, "", "  "); err != nil {
		return string(raw)
	}
	return b.String()
}
