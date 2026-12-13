// Package repocheck holds the rules that apply to the repository as a whole
// rather than to one package: the binary's name in every document, the
// release decision the workflow makes, the DICOM edition every generated
// table is taken from, the meaning of WithContext in exported names, and
// that only binary values are padded with a NUL. Each was written after a
// mistake the rule now prevents. The package has tests alone and nothing
// imports it.
package repocheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

const modulePath = "github.com/amrshadid/go-dicom"

// TestMain runs the tests from the module root, where the paths they read
// and the files git lists are relative to.
func TestMain(m *testing.M) {
	root, err := moduleRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Chdir(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// moduleRoot is the nearest directory above this one holding go.mod.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod above %s", dir)
		}
		dir = parent
	}
}

// goPackage is what the tests read of a package of the module: its import
// path below the module, its directory and its Go files, tests left out.
type goPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
}

var (
	packagesOnce  sync.Once
	packagesCache map[string]*goPackage
	packagesErr   error
)

// modulePackages lists the packages of the module by their import path
// below it ("dataset", "internal/cli"), the module's own as ".".
func modulePackages(t *testing.T) map[string]*goPackage {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on the PATH")
	}
	packagesOnce.Do(func() { packagesCache, packagesErr = loadPackages() })
	if packagesErr != nil {
		t.Fatal(packagesErr)
	}
	return packagesCache
}

func loadPackages() (map[string]*goPackage, error) {
	out, err := exec.Command("go", "list", "-e", "-json=ImportPath,Dir,GoFiles", "./...").Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v\n%s", err, out)
	}
	packages := map[string]*goPackage{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("reading go list output: %v", err)
		}
		if p.ImportPath == modulePath {
			p.ImportPath = "."
		} else {
			p.ImportPath = strings.TrimPrefix(p.ImportPath, modulePath+"/")
		}
		packages[p.ImportPath] = &p
	}
	// An empty or misread list would let every check pass.
	if p := packages["dataset"]; p == nil || len(p.GoFiles) == 0 {
		return nil, fmt.Errorf("go list did not report the dataset package's files; its output is not what this test reads:\n%s", out)
	}
	return packages, nil
}

// sortedPaths is the import paths of packages in order.
func sortedPaths(packages map[string]*goPackage) []string {
	paths := make([]string, 0, len(packages))
	for path := range packages {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}
