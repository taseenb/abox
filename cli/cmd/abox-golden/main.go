// Command abox-golden compares the cases that a replay recorded (scripts/golden/replay.sh) with their recordings, or
// writes them as new recordings. A `go run` tool, never in a release binary.
//
//	go run ./cmd/abox-golden [-record] [-bases "CASE CASE"] RECORDINGS NEW FOLDER...
//
// NEW holds each case whole, as FOLDER/CASE.txt. A recording has the same name and may hold only the case's change from
// a base (package golden).
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/golden"
)

// shown is how many lines of one case's difference are printed.
const shown = 40

func main() {
	record := flag.Bool("record", false, "write the recordings")
	bases := flag.String("bases", "", "the cases that others may be written as changes of; a later one may itself be a change of an earlier one")
	flag.Parse()
	if flag.NArg() < 3 {
		flag.Usage()
		os.Exit(2)
	}
	old, folders := flag.Arg(0), flag.Args()[2:]
	cases, err := whole(flag.Arg(1), folders)
	ok := err == nil
	if err == nil && *record {
		err = write(old, folders, cases, strings.Fields(*bases))
	} else if err == nil {
		ok, err = compare(os.Stdout, old, folders, cases)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "abox-golden:", err)
	}
	if err != nil || !ok {
		os.Exit(1)
	}
}

// whole reads the new cases by name (FOLDER/CASE).
func whole(dir string, folders []string) (map[string]string, error) {
	out := map[string]string{}
	for _, folder := range folders {
		names, err := caseNames(dir, folder)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			text, err := os.ReadFile(filepath.Join(dir, name+".txt"))
			if err != nil {
				return nil, err
			}
			out[name] = string(text)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no case of %s", dir, strings.Join(folders, " "))
	}
	return out, nil
}

func caseNames(dir, folder string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, folder, "*.txt"))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, folder+"/"+strings.TrimSuffix(filepath.Base(f), ".txt"))
	}
	return names, nil
}

func write(dir string, folders []string, cases map[string]string, bases []string) error {
	for _, folder := range folders {
		if err := os.RemoveAll(filepath.Join(dir, folder)); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(dir, folder), 0o755); err != nil {
			return err
		}
	}
	known := map[string]string{}
	for _, base := range bases {
		text, ok := cases[base]
		if !ok {
			return fmt.Errorf("no case %s to write the others as changes of", base)
		}
		if err := os.WriteFile(filepath.Join(dir, base+".txt"), []byte(golden.Pack(text, known)), 0o644); err != nil {
			return err
		}
		known[base] = text
	}
	for name, text := range cases {
		if slices.Contains(bases, name) {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(golden.Pack(text, known)), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%d cases recorded\n", len(cases))
	return nil
}

func compare(out io.Writer, dir string, folders []string, cases map[string]string) (bool, error) {
	ok, compared := true, 0
	for _, folder := range folders {
		names, err := caseNames(dir, folder)
		if err != nil {
			return false, err
		}
		for _, name := range names {
			got, there := cases[name]
			if !there {
				ok = false
				fmt.Fprintf(out, "MISSING %s\n", name)
				continue
			}
			want, err := golden.Read(dir, name)
			if err != nil {
				return false, err
			}
			compared++
			if diff := golden.Differences(want, got); diff != "" {
				ok = false
				fmt.Fprintf(out, "DIFF %s\n%s", name, indent(diff))
			}
			delete(cases, name)
		}
	}
	for _, name := range sorted(cases) {
		ok = false
		fmt.Fprintf(out, "UNRECORDED %s\n", name)
	}
	if compared == 0 {
		return false, fmt.Errorf("nothing compared")
	}
	fmt.Fprintf(out, "%d cases compared\n", compared)
	return ok, nil
}

func sorted(cases map[string]string) []string {
	names := make([]string, 0, len(cases))
	for name := range cases {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func indent(diff string) string {
	lines := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	if more := len(lines) - shown; more > 0 {
		lines = append(lines[:shown], fmt.Sprintf("(%d more lines)", more))
	}
	return "    " + strings.Join(lines, "\n    ") + "\n"
}
