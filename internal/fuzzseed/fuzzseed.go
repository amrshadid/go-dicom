// Package fuzzseed gathers the seeds a fuzz target starts from: small files
// the repository already holds, so that a target explores from real structure
// and no large binary is committed for it.
//
// It is for fuzz tests only. A pattern is relative to the directory of the
// test, as for filepath.Glob.
package fuzzseed

import (
	"os"
	"path/filepath"
	"sort"
)

// Files returns the contents of the files the patterns match, in name order,
// leaving out any larger than max bytes. A pattern that matches nothing is
// not an error: a seed that is not there is one the target does without.
func Files(max int64, patterns ...string) [][]byte {
	var names []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		names = append(names, matches...)
	}
	sort.Strings(names)
	var out [][]byte
	for _, name := range names {
		info, err := os.Stat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > max {
			continue
		}
		if data, err := os.ReadFile(name); err == nil {
			out = append(out, data)
		}
	}
	return out
}
