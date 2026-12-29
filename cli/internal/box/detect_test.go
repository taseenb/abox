package box

import (
	"strings"
	"testing"
)

func files(text map[string]string, names ...string) RepoFiles {
	f := RepoFiles{Names: map[string]bool{}, Text: text}
	for _, n := range names {
		f.Names[n] = true
	}
	for n := range text {
		f.Names[n] = true
	}
	return f
}

func TestTheDetectionTable(t *testing.T) {
	pkg := func(extra string) string { return `{"name":"x","scripts":{"test":"vitest"}` + extra + `}` }
	for _, c := range []struct {
		name                string
		f                   RepoFiles
		stacks, setup, test string
		needs               string
	}{
		{"npm with a lock", files(map[string]string{"package.json": pkg("")}, "package-lock.json"), "node", "npm ci", "npm test", ""},
		{"npm without a lock (ky)", files(map[string]string{"package.json": pkg("")}), "node", "npm install", "npm test", ""},
		{"pnpm by its lock", files(map[string]string{"package.json": pkg("")}, "pnpm-lock.yaml"), "node", "pnpm install --frozen-lockfile", "pnpm test", "pnpm"},
		{"packageManager first (vite)", files(map[string]string{"package.json": pkg(`,"packageManager":"pnpm@12.21.0"`)}, "pnpm-lock.yaml", "package-lock.json"), "node", "pnpm install --frozen-lockfile", "pnpm test", "pnpm"},
		{"yarn classic", files(map[string]string{"package.json": pkg("")}, "yarn.lock"), "node", "yarn install --frozen-lockfile", "yarn test", "yarn"},
		{"yarn berry", files(map[string]string{"package.json": pkg(`,"packageManager":"yarn@4.5.0"`)}, "yarn.lock"), "node", "yarn install --immutable", "yarn test", "yarn"},
		{"bun", files(map[string]string{"package.json": pkg("")}, "bun.lockb"), "node", "bun install --frozen-lockfile", "bun test", "bun"},
		{"npm init's test is none", files(map[string]string{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`}, "package-lock.json"), "node", "npm ci", "", ""},
		{"go", files(nil, "go.mod"), "go", "go mod download", "go test ./...", "go"},
		{"go with a make test (cobra)", files(map[string]string{"Makefile": "lint:\n\tgolangci-lint run\n\ntest:\n\tgo test ./...\n"}, "go.mod"), "go", "go mod download", "make test", "go"},
		{"uv", files(map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\n"}, "uv.lock"), "python", "uv sync", "uv run pytest", "uv"},
		{"poetry (poetry)", files(map[string]string{"pyproject.toml": "[tool.poetry.group.test.dependencies]\npytest = \"^8\"\n"}, "poetry.lock"), "python", "poetry install", "poetry run pytest", "poetry"},
		{"pyproject alone, no pytest (ruff-pre-commit)", files(map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n"}), "python", "python3 -m venv .venv && .venv/bin/pip install -e .", "", ""},
		{"pyproject alone, pytest", files(map[string]string{"pyproject.toml": "[project]\n"}, "conftest.py"), "python", "python3 -m venv .venv && .venv/bin/pip install -e .", ".venv/bin/python -m pytest", ""},
		{"rust (ripgrep)", files(nil, "Cargo.toml"), "rust", "cargo fetch", "cargo test", "cargo"},
		{"a Makefile without test adds nothing (n)", files(map[string]string{"package.json": `{"scripts":{"test":"test/bin/run-all-tests"}}`, "Makefile": "install:\n\tcp bin/n /usr/local/bin\n"}, "package-lock.json"), "node", "npm ci", "npm test", ""},
		{"several stacks, make test (pydantic-core)", files(map[string]string{"package.json": `{"scripts":{"test":"node tests/emscripten_runner.js"}}`, "pyproject.toml": "[tool.pytest.ini_options]\n", "Makefile": "test: build-dev\n\tpytest\n"}, "Cargo.toml", "uv.lock"), "node python rust", "npm install|uv sync|cargo fetch", "make test", "uv cargo"},
		{"nothing known", files(map[string]string{"Makefile": "all:\n\techo\n"}, "README.md"), "", "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := DetectCommands(c.f)
			got := []string{strings.Join(p.Stacks, " "), strings.Join(p.Setup, "|"), strings.Join(p.Test, "|"), strings.Join(p.Needs, " ")}
			want := []string{c.stacks, c.setup, c.test, c.needs}
			for i, what := range []string{"stacks", "setup", "test", "needs"} {
				if got[i] != want[i] {
					t.Errorf("%s: %q, want %q", what, got[i], want[i])
				}
			}
		})
	}
}

// A repository that pins its runtimes (mise, asdf, nvm, pyenv files) is said to: the mise extension installs them.
func TestPinnedRuntimesAreNoticed(t *testing.T) {
	for _, name := range []string{"mise.toml", ".tool-versions", ".nvmrc", ".python-version"} {
		if !DetectCommands(files(nil, name)).Pins {
			t.Errorf("%s does not pin", name)
		}
	}
	if DetectCommands(files(nil, "go.mod")).Pins {
		t.Error("go.mod pins nothing")
	}
}
