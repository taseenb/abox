package extflow

import (
	"os"
	"path/filepath"
	"testing"
)

// A folder named "." or ".." is sent under its own name, never as ".", which the box's --source-json refuses.
func TestAFolderSourceIsNamedByItsBaseName(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for from, want := range map[string]string{".": filepath.Base(wd), "..": filepath.Base(filepath.Dir(wd)), "a/b/hello": "hello"} {
		if got := folderLocation(from); got != want || sentProblem(got) {
			t.Errorf("%q: %q, want %q", from, got, want)
		}
	}
}

func sentProblem(location string) bool {
	return location == "." || location == ".." || filepath.Base(location) != location
}
