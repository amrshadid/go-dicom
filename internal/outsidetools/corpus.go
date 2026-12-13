package outsidetools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/atomicfile"
)

// The corpus of instances other tools wrote. A reader that is only tested on
// what this library wrote has been tested against itself, so each reader is
// also run on files made by highdicom, dcmqi, DCMTK, pydicom and by the
// scanners and tools behind the public archives, and what it reports is
// compared with what another tool reports for the same bytes.
//
// testdata/interop/MANIFEST lists every file, one per line, four fields
// separated by spaces:
//
//	<sha256> <name> <license> <source>
//
// A source of "-" means the file is committed under testdata/interop/ (small
// and redistributable: highdicom's test files are MIT, dcmqi's BSD-3,
// pydicom-seg's MIT). Any other source is a URL: the file is too large to
// commit, it is downloaded by the network job into the cache directory and
// checked against its hash, and is never committed. Lines starting with "#"
// are comments. The licenses and attributions are in THIRD_PARTY_NOTICES.
//
// Every file is pinned by SHA-256, so a source that changes under its URL
// fails the check instead of changing what a test means.

const (
	// NetworkVar enables the downloads of the corpus files that are not
	// committed. The network job sets it.
	NetworkVar = "GODICOM_INTEROP_NETWORK"
	// CacheVar names the directory downloaded files are kept in; the user
	// cache directory when unset.
	CacheVar = "GODICOM_INTEROP_CACHE"
)

// Entry is one line of the manifest.
type Entry struct {
	SHA256  string
	Name    string
	License string
	// Source is "-" for a committed file, else the URL it is downloaded from.
	Source string
}

// Manifest is the parsed list of corpus files.
type Manifest struct {
	dir     string // testdata/interop
	entries map[string]Entry
}

// corpusDir is testdata/interop at the root of the module, found from this
// file's own location so it does not depend on the test's working directory.
func corpusDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "interop")
}

// ParseManifest reads manifest text; dir is where committed files live.
func ParseManifest(dir, text string) (*Manifest, error) {
	m := &Manifest{dir: dir, entries: map[string]Entry{}}
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 4 {
			return nil, fmt.Errorf("manifest line %d: want <sha256> <name> <license> <source>, got %d fields", n+1, len(f))
		}
		if len(f[0]) != 64 {
			return nil, fmt.Errorf("manifest line %d: %q is not a SHA-256", n+1, f[0])
		}
		if _, dup := m.entries[f[1]]; dup {
			return nil, fmt.Errorf("manifest line %d: %s is listed twice", n+1, f[1])
		}
		if strings.Contains(f[1], "..") || filepath.IsAbs(f[1]) {
			return nil, fmt.Errorf("manifest line %d: name %q leaves the corpus directory", n+1, f[1])
		}
		m.entries[f[1]] = Entry{SHA256: strings.ToLower(f[0]), Name: f[1], License: f[2], Source: f[3]}
	}
	return m, nil
}

// LoadManifest reads testdata/interop/MANIFEST.
func LoadManifest() (*Manifest, error) {
	dir := corpusDir()
	data, err := os.ReadFile(filepath.Join(dir, "MANIFEST"))
	if err != nil {
		return nil, err
	}
	return ParseManifest(dir, string(data))
}

// Names lists the files of the manifest.
func (m *Manifest) Names() []string {
	var names []string
	for n := range m.entries {
		names = append(names, n)
	}
	return names
}

// Entry returns one line of the manifest.
func (m *Manifest) Entry(name string) (Entry, bool) {
	e, ok := m.entries[name]
	return e, ok
}

// FileHash is the SHA-256 of a file, as lower-case hex.
func FileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Path returns the local path of a corpus file whose bytes have been checked
// against the manifest. A committed file is read in place. A downloaded one
// is fetched first when NetworkVar is set, and otherwise the test is skipped
// (failed under RequireVar). A hash that does not match is always a failure:
// the file is not what the manifest pins.
func (m *Manifest) Path(t testing.TB, name string) string {
	t.Helper()
	e, ok := m.entries[name]
	if !ok {
		t.Fatalf("%s is not in testdata/interop/MANIFEST", name)
	}
	var p string
	if e.Source == "-" {
		p = filepath.Join(m.dir, e.Name)
	} else {
		cache := os.Getenv(CacheVar)
		if cache == "" {
			base, err := os.UserCacheDir()
			if err != nil {
				base = os.TempDir()
			}
			cache = filepath.Join(base, "go-dicom-interop")
		}
		p = filepath.Join(cache, e.SHA256[:16]+"-"+filepath.Base(e.Name))
		if _, err := os.Stat(p); err != nil {
			if os.Getenv(NetworkVar) == "" {
				missing(t, "%s is not downloaded; set %s to fetch it (%s)", name, NetworkVar, e.Source)
			}
			if err := download(e.Source, p); err != nil {
				t.Fatalf("downloading %s: %v", e.Source, err)
			}
		}
	}
	got, err := FileHash(p)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if got != e.SHA256 {
		t.Fatalf("%s: SHA-256 is %s, the manifest pins %s", name, got, e.SHA256)
	}
	return p
}

// download fetches a URL to a file that appears whole or not at all, so a cut
// transfer never leaves a file the cache would take for a finished one.
func download(url, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return atomicfile.Replace(dest, 0o644, func(f *os.File) error {
		_, err := io.Copy(f, resp.Body)
		return err
	})
}
