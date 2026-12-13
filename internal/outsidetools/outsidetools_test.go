package outsidetools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// stopped is what the recording test double panics with on a skip or a
// failure, so a test can assert that the harness would have ended a test.
type stopped struct{ msg string }

// recorder stands in for *testing.T and records whether the harness skipped
// or failed instead of ending the real test.
type recorder struct {
	testing.TB
	skipped, failed bool
	msg             string
}

func (r *recorder) Helper() {}
func (r *recorder) Skipf(f string, a ...any) {
	r.skipped, r.msg = true, fmt.Sprintf(f, a...)
	panic(stopped{r.msg})
}
func (r *recorder) Fatalf(f string, a ...any) {
	r.failed, r.msg = true, fmt.Sprintf(f, a...)
	panic(stopped{r.msg})
}

// run calls f against a recorder and returns it once f stops or returns.
func run(f func(testing.TB)) (r *recorder) {
	r = &recorder{}
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(stopped); !ok {
				panic(p)
			}
		}
	}()
	f(r)
	return r
}

func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// TestParseDciodvfySortsTheOutput: errors and warnings are told apart, and an
// IOD the snapshot has no definition of is "not known", not an error.
func TestParseDciodvfySortsTheOutput(t *testing.T) {
	out := "Warning: (0008,0005) Value 1 ISO_IR 192 defined term\n" +
		"Error: (0010,0020) <PatientID> Missing attribute Type 1\n" +
		"Error: Information Object Not found\n"
	r := parseDciodvfy([]byte(out))
	if r.Known {
		t.Error("an unknown IOD was reported as known")
	}
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "PatientID") {
		t.Errorf("errors: %q", r.Errors)
	}
	if len(r.Warnings) != 1 {
		t.Errorf("warnings: %q", r.Warnings)
	}
	if !parseDciodvfy([]byte("")).Known {
		t.Error("an empty report was reported as unknown")
	}
}

// TestAMissingToolSkipsUnlessRequired: a laptop without a tool skips; the CI
// job, which sets GODICOM_REQUIRE_INTEROP, fails instead, so a check that did
// not run cannot pass for one that did.
func TestAMissingToolSkipsUnlessRequired(t *testing.T) {
	t.Setenv("GODICOM_DCMQI_BIN", t.TempDir())
	t.Setenv(RequireVar, "")
	if r := run(func(tb testing.TB) { Dcmqi(tb, "segimage2itkimage") }); !r.skipped {
		t.Error("an absent tool did not skip")
	}
	t.Setenv(RequireVar, "1")
	if r := run(func(tb testing.TB) { Dcmqi(tb, "segimage2itkimage") }); !r.failed {
		t.Error("an absent tool did not fail where it is required")
	}
}

// TestDcmqiIsFoundInItsDirectory: the directory named by GODICOM_DCMQI_BIN is
// searched, and PATH is not consulted when it is set.
func TestDcmqiIsFoundInItsDirectory(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "tid1500reader")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GODICOM_DCMQI_BIN", dir)
	var got string
	run(func(tb testing.TB) { got = Dcmqi(tb, "tid1500reader") })
	if got != want {
		t.Errorf("found %q, want %q", got, want)
	}
}

// TestDcmtkOnPathMustBeDcmtks: a program on PATH with a DCMTK name that does
// not say it is DCMTK's, as pynetdicom's console scripts do not, counts as
// absent; one in DCMTK_BIN is taken as it is.
func TestDcmtkOnPathMustBeDcmtks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in programs are shell scripts")
	}
	dir := t.TempDir()
	write := func(name, version string) {
		script := "#!/bin/sh\necho '" + version + "'\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("movescu", "pynetdicom movescu 2.1.0")
	write("findscu", "$dcmtk: findscu v3.7.0 $")
	t.Setenv("DCMTK_BIN", "")
	t.Setenv("PATH", dir)
	t.Setenv(RequireVar, "")
	if r := run(func(tb testing.TB) { Dcmtk(tb, "movescu") }); !r.skipped {
		t.Error("pynetdicom's movescu was taken for DCMTK's")
	}
	var got string
	if r := run(func(tb testing.TB) { got = Dcmtk(tb, "findscu") }); r.skipped || r.failed || got == "" {
		t.Errorf("DCMTK's findscu on PATH was not found: %+v", r)
	}
	t.Setenv("DCMTK_BIN", dir)
	if r := run(func(tb testing.TB) { got = Dcmtk(tb, "movescu") }); r.skipped || got != filepath.Join(dir, "movescu") {
		t.Errorf("a program in DCMTK_BIN was not taken as it is: %q, %+v", got, r)
	}
}

// TestPythonWithSkipsForAModuleItCannotImport: an interpreter that cannot
// import a module asked for skips the test, or fails it where required.
func TestPythonWithSkipsForAModuleItCannotImport(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	t.Setenv(RequireVar, "")
	if r := run(func(tb testing.TB) { PythonWith(tb, "no_such_module_for_go_dicom") }); !r.skipped {
		t.Error("a module python3 cannot import did not skip")
	}
	t.Setenv(RequireVar, "1")
	if r := run(func(tb testing.TB) { PythonWith(tb, "no_such_module_for_go_dicom") }); !r.failed {
		t.Error("a module python3 cannot import did not fail where it is required")
	}
	var got string
	if r := run(func(tb testing.TB) { got = PythonWith(tb, "json") }); r.failed || r.skipped || got == "" {
		t.Errorf("python3 with json: %q, %+v", got, r)
	}
}

// TestManifestRefusesMalformedLines pins what a manifest line must hold.
func TestManifestRefusesMalformedLines(t *testing.T) {
	good := strings.Repeat("a", 64)
	for name, text := range map[string]string{
		"fields":    good + " x.dcm MIT",
		"hash":      "abc x.dcm MIT -",
		"duplicate": good + " x.dcm MIT -\n" + good + " x.dcm MIT -",
		"escape":    good + " ../x.dcm MIT -",
	} {
		if _, err := ParseManifest(t.TempDir(), text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ParseManifest(t.TempDir(), "# comment\n\n"+good+" x.dcm MIT -\n"); err != nil {
		t.Errorf("a good manifest was refused: %v", err)
	}
}

// TestCorpusPathChecksTheHash: a committed file is returned when its bytes are
// the pinned ones, and a file that changed is a failure, never a skip.
func TestCorpusPathChecksTheHash(t *testing.T) {
	dir := t.TempDir()
	data := []byte("DICM bytes")
	if err := os.WriteFile(filepath.Join(dir, "a.dcm"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(dir, hashOf(data)+" a.dcm MIT -")
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if r := run(func(tb testing.TB) { got = m.Path(tb, "a.dcm") }); r.failed || r.skipped {
		t.Fatalf("a pinned file was refused: %s", r.msg)
	}
	if got != filepath.Join(dir, "a.dcm") {
		t.Errorf("path %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.dcm"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(func(tb testing.TB) { m.Path(tb, "a.dcm") })
	if !r.failed || !strings.Contains(r.msg, "pins") {
		t.Errorf("a changed file did not fail: %+v", r)
	}
	if r := run(func(tb testing.TB) { m.Path(tb, "absent.dcm") }); !r.failed {
		t.Error("a name outside the manifest did not fail")
	}
}

// TestCorpusDownloadIsPinnedAndCached: a file that is not committed is
// downloaded only when the network is enabled, is checked against its hash,
// and is fetched once.
func TestCorpusDownloadIsPinnedAndCached(t *testing.T) {
	data := []byte("a large file")
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	t.Setenv(CacheVar, t.TempDir())
	m, err := ParseManifest(t.TempDir(), hashOf(data)+" big/b.dcm CC-BY-4.0 "+srv.URL+"/b.dcm\n"+
		hashOf([]byte("other"))+" big/c.dcm CC-BY-4.0 "+srv.URL+"/c.dcm")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(NetworkVar, "")
	t.Setenv(RequireVar, "")
	if r := run(func(tb testing.TB) { m.Path(tb, "big/b.dcm") }); !r.skipped || hits != 0 {
		t.Errorf("downloaded without the network enabled: %+v, %d hits", r, hits)
	}
	t.Setenv(NetworkVar, "1")
	for i := 0; i < 2; i++ {
		var p string
		if r := run(func(tb testing.TB) { p = m.Path(tb, "big/b.dcm") }); r.failed || r.skipped {
			t.Fatalf("download refused: %s", r.msg)
		}
		if b, err := os.ReadFile(p); err != nil || string(b) != string(data) {
			t.Fatalf("cached bytes %q, %v", b, err)
		}
	}
	if hits != 1 {
		t.Errorf("fetched %d times, want once", hits)
	}
	// The server sends bytes other than the pinned ones for c.dcm.
	if r := run(func(tb testing.TB) { m.Path(tb, "big/c.dcm") }); !r.failed {
		t.Error("a download that does not match its hash was accepted")
	}
}

// TestTheOutsideToolsRun: each tool that is installed starts and says what it
// is, so a broken install shows here and not as a confusing failure in the
// check that needs it. highdicom's version is the one a report records.
func TestTheOutsideToolsRun(t *testing.T) {
	t.Run("highdicom", func(t *testing.T) {
		python, version := Python(t)
		out := RunPython(t, python, "import pydicom, scipy, numpy; print(pydicom.__version__, scipy.__version__, numpy.__version__)")
		t.Logf("highdicom %s; pydicom, scipy, numpy %s", version, strings.TrimSpace(out))
	})
	t.Run("dcmqi", func(t *testing.T) {
		out, _ := exec.Command(Dcmqi(t, "segimage2itkimage"), "--help").CombinedOutput()
		if !strings.Contains(string(out), "dcmqi") {
			t.Errorf("segimage2itkimage --help: %s", out)
		}
	})
	t.Run("dcm4che", func(t *testing.T) {
		out, _ := exec.Command(Dcm4che(t, "mppsscu"), "--version").CombinedOutput()
		if !strings.Contains(string(out), "mppsscu") {
			t.Errorf("mppsscu --version: %s", out)
		}
	})
	t.Run("dciodvfy", func(t *testing.T) {
		out, _ := exec.Command(Dciodvfy(t), "-help").CombinedOutput()
		if !strings.Contains(string(out), "Usage") {
			t.Errorf("dciodvfy -help: %s", out)
		}
	})
}

// TestTheCommittedManifestParses: the manifest in the repository is valid and
// every committed file in it is there with the pinned hash, and so is every
// downloaded one where the network is enabled.
func TestTheCommittedManifestParses(t *testing.T) {
	m, err := LoadManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range m.Names() {
		// A file that is downloaded is fetched and checked only where the
		// network is enabled.
		if e, _ := m.Entry(name); e.Source == "-" || os.Getenv(NetworkVar) != "" {
			m.Path(t, name)
		}
	}
}
