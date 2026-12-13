// Package outsidetools finds the outside implementations that the authoring
// tests check this library against, and runs them. It is for tests only.
//
// Every serious defect found in the writers so far was code that agreed with
// itself (CONFORMANCE.md section 9), so each object written is read back by a
// tool that is not this library: dciodvfy (dicom3tools), highdicom and pydicom
// (Python), dcmqi, and DCMTK. The tools are test oracles; they are never
// linked and never required to build or use the library.
//
// A tool that is absent skips the test that needs it, so a laptop without it
// still passes. In CI the interop job installs every tool and sets
// GODICOM_REQUIRE_INTEROP, which turns a missing tool into a failure, so a
// skipped check cannot pass for a verified one.
//
// The tools are found through these environment variables, then PATH:
//
//	GODICOM_DCIODVFY         the dciodvfy binary
//	GODICOM_HIGHDICOM_PYTHON a Python with highdicom, pydicom and numpy
//	                         (and scipy and matplotlib for the checks that
//	                         use them); scripts/ and the interop job build it
//	GODICOM_DCMQI_BIN        the bin directory of a dcmqi release
//	                         (scripts/tools/install-dcmqi.sh)
//	DCMTK_BIN                a directory holding DCMTK's programs
//	(PATH only)              OpenJPEG's opj_compress, opj_decompress, opj_dump
//	GODICOM_DCM4CHE_BIN      the bin directory of a dcm4che release
//	                         (scripts/tools/install-dcm4che.sh), whose scripts
//	                         need java
//	(PATH only)              OpenSSL 3's openssl, for the TLS profiles
//	GODICOM_FFMPEG_BIN       a directory holding ffmpeg and ffprobe, built
//	                         with libx264 and libx265, the oracle of the
//	                         video readers and decoders
package outsidetools

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// RequireVar is the environment variable that turns a missing tool into a
// test failure instead of a skip.
const RequireVar = "GODICOM_REQUIRE_INTEROP"

// missing skips the test, or fails it where the interop job requires every
// tool.
func missing(t testing.TB, format string, args ...any) {
	t.Helper()
	if os.Getenv(RequireVar) != "" {
		t.Fatalf(RequireVar+" is set but "+format, args...)
	}
	t.Skipf(format, args...)
}

// find returns the program name from dir when dir is set, else from PATH.
func find(dir, name string) (string, bool) {
	if dir != "" {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
		return "", false
	}
	p, err := exec.LookPath(name)
	return p, err == nil
}

// FindDciodvfy returns the path of David Clunie's IOD verifier, from
// GODICOM_DCIODVFY or PATH, and false when there is none
// (scripts/tools/install-dicom3tools.sh builds it). A test that has more to check
// than dciodvfy uses it, to go on without it.
func FindDciodvfy() (string, bool) {
	if p := os.Getenv("GODICOM_DCIODVFY"); p != "" {
		return p, true
	}
	p, err := exec.LookPath("dciodvfy")
	return p, err == nil
}

// Dciodvfy is FindDciodvfy for a test that is about nothing else: it skips
// the test when there is no verifier, and fails it where RequireVar is set.
func Dciodvfy(t testing.TB) string {
	t.Helper()
	p, ok := FindDciodvfy()
	if !ok {
		missing(t, "dciodvfy is not installed (scripts/tools/install-dicom3tools.sh), and GODICOM_DCIODVFY is not set")
	}
	return p
}

// DciodvfyResult is what dciodvfy reported for one file.
type DciodvfyResult struct {
	// Errors holds every line that starts with "Error", except the one for
	// an IOD the installed snapshot has no definition of.
	Errors []string
	// Warnings holds every line that starts with "Warning".
	Warnings []string
	// Known is false when dciodvfy has no definition of the file's IOD. It
	// then still checks the modules it can, and Errors holds only those.
	Known bool
	// Output is dciodvfy's whole output, for a failure message.
	Output string
}

// Verify runs dciodvfy on a file and sorts what it prints. It exits non-zero
// for any error found, so the exit status is not looked at; a crash by a
// signal is an error of the harness and fails the test, because what was
// printed before it is not the whole check.
func Verify(t testing.TB, path string) DciodvfyResult {
	t.Helper()
	out, err := exec.Command(Dciodvfy(t), path).CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) && !exit.Exited() {
		t.Fatalf("dciodvfy stopped by a signal on %s (%v): %s", path, exit, out)
	}
	return parseDciodvfy(out)
}

func parseDciodvfy(out []byte) DciodvfyResult {
	r := DciodvfyResult{Known: true, Output: string(out)}
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "Error"):
			if strings.Contains(line, "Information Object Not found") {
				r.Known = false
				continue
			}
			r.Errors = append(r.Errors, line)
		case strings.HasPrefix(line, "Warning"):
			r.Warnings = append(r.Warnings, line)
		}
	}
	if bytes.Contains(out, []byte("Information Object Not found")) {
		r.Known = false
	}
	return r
}

// Python returns the interpreter that has highdicom, pydicom and numpy, from
// GODICOM_HIGHDICOM_PYTHON, and skips the test when there is none. The
// version of highdicom it imports is returned too, for the record a report
// keeps.
func Python(t testing.TB) (python, highdicomVersion string) {
	t.Helper()
	python = os.Getenv("GODICOM_HIGHDICOM_PYTHON")
	if python == "" {
		missing(t, "GODICOM_HIGHDICOM_PYTHON is not set (a Python with highdicom, pydicom and numpy)")
	}
	out, err := exec.Command(python, "-I", "-c",
		"import highdicom, pydicom, numpy; print(highdicom.__version__)").CombinedOutput()
	if err != nil {
		missing(t, "%s cannot import highdicom, pydicom and numpy: %v: %s", python, err, out)
	}
	return python, strings.TrimSpace(string(out))
}

// RunPython runs a script with the interpreter of Python, in isolated mode so
// nothing next to the script or in the working directory is imported, and
// returns what it printed on standard output. A failure ends the test with
// the script's standard error.
func RunPython(t testing.TB, python, script string, args ...string) string {
	t.Helper()
	cmd := exec.Command(python, append([]string{"-I", "-c", script}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python failed: %v\n%s", err, stderr.String())
	}
	return string(out)
}

// PydicomDataVar names the directory of pydicom's test_files.
const PydicomDataVar = "GODICOM_PYDICOM_DATA"

// PydicomDataDir returns pydicom's test_files directory from GODICOM_PYDICOM_DATA,
// "" when it is not set, for a test that goes on over what else it has.
func PydicomDataDir() string { return os.Getenv(PydicomDataVar) }

// PydicomData is PydicomDataDir for a test that is about the corpus: it skips
// the test when the directory is not set, and fails it where RequireVar is set.
func PydicomData(t testing.TB) string {
	t.Helper()
	dir := PydicomDataDir()
	if dir == "" {
		missing(t, "%s is not set (pydicom's test_files directory)", PydicomDataVar)
	}
	return dir
}

// Dcmqi returns the path of one dcmqi program (segimage2itkimage,
// itkimage2segimage, tid1500reader, ...), from GODICOM_DCMQI_BIN or PATH, and
// skips the test when it is not there (scripts/tools/install-dcmqi.sh).
func Dcmqi(t testing.TB, program string) string {
	t.Helper()
	p, ok := find(os.Getenv("GODICOM_DCMQI_BIN"), program)
	if !ok {
		missing(t, "dcmqi's %s is not installed (scripts/tools/install-dcmqi.sh), and GODICOM_DCMQI_BIN does not hold it", program)
	}
	return p
}

// Dcmtk returns the path of one DCMTK program (dsrdump, dcm2pdf, dcmpschk,
// movescu, ...), from DCMTK_BIN or PATH, and skips the test when it is not
// there. pynetdicom installs console scripts with DCMTK's names (echoscu,
// findscu, movescu, storescp, ...), so a program found on PATH must say it is
// DCMTK's in its --version output; one that does not counts as absent.
func Dcmtk(t testing.TB, program string) string {
	t.Helper()
	dir := os.Getenv("DCMTK_BIN")
	p, ok := find(dir, program)
	if ok && dir == "" {
		out, _ := exec.Command(p, "--version").CombinedOutput()
		ok = strings.Contains(strings.ToLower(string(out)), "dcmtk")
	}
	if !ok {
		missing(t, "DCMTK's %s is not installed, and DCMTK_BIN does not hold it", program)
	}
	return p
}

// Dcm2niix returns the path of Chris Rorden's dcm2niix, from PATH, and skips
// the test when it is not there: the reference DICOM to NIfTI converter, for
// where a NIfTI file places its voxels.
func Dcm2niix(t testing.TB) string {
	t.Helper()
	p, ok := find("", "dcm2niix")
	if !ok {
		missing(t, "dcm2niix is not installed")
	}
	return p
}

// Dcm4che returns the path of one dcm4che tool's script (stowrs, xml2dcm,
// findscu, ...), from GODICOM_DCM4CHE_BIN or PATH, and skips the test when
// it is not there or there is no java to run it with. DCMTK has programs of
// the same names (xml2dcm, findscu, storescu), and dcm4che's version line
// does not name it, so a script counts as dcm4che's only when the lib
// directory beside its bin holds dcm4che's core jar, which it runs.
func Dcm4che(t testing.TB, program string) string {
	t.Helper()
	p, ok := find(os.Getenv("GODICOM_DCM4CHE_BIN"), program)
	if ok {
		resolved, err := filepath.EvalSymlinks(p)
		jars, _ := filepath.Glob(filepath.Join(filepath.Dir(resolved), "..", "lib", "dcm4che-core-*.jar"))
		ok = err == nil && len(jars) > 0
	}
	if !ok {
		missing(t, "dcm4che's %s is not installed, and GODICOM_DCM4CHE_BIN does not hold it", program)
		return ""
	}
	if out, err := exec.Command("java", "-version").CombinedOutput(); err != nil {
		missing(t, "dcm4che's %s needs java, which does not run: %v: %s", program, err, bytes.TrimSpace(out))
		return ""
	}
	return p
}

// PythonWith returns the python3 on PATH when it can import every one of
// modules, and skips the test otherwise (fails it where RequireVar is set).
// It is the finder for the checks against pynetdicom, pydicom or jellyfish
// that need no more than a plain interpreter; Python is the one for
// highdicom.
func PythonWith(t testing.TB, modules ...string) string {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		missing(t, "python3 is not installed: %v", err)
		return ""
	}
	if len(modules) > 0 {
		if out, err := exec.Command(python, "-I", "-c", "import "+strings.Join(modules, ", ")).CombinedOutput(); err != nil {
			missing(t, "%s cannot import %s: %v: %s", python, strings.Join(modules, ", "), err, bytes.TrimSpace(out))
			return ""
		}
	}
	return python
}

// Pynetdicom is PythonWith(t, "pynetdicom"): the interpreter the network
// interoperability checks run pynetdicom scripts with.
func Pynetdicom(t testing.TB) string {
	t.Helper()
	return PythonWith(t, "pynetdicom")
}

// OpenSSL returns the openssl on PATH when it is OpenSSL 3 or later, and
// skips the test otherwise (fails it where RequireVar is set): the TLS
// profile checks run its s_client against this library's servers, and
// macOS's /usr/bin/openssl is LibreSSL, whose options differ.
func OpenSSL(t testing.TB) string {
	t.Helper()
	p, ok := find("", "openssl")
	if ok {
		out, _ := exec.Command(p, "version").CombinedOutput()
		v := string(out)
		ok = strings.HasPrefix(v, "OpenSSL ") && !strings.HasPrefix(v, "OpenSSL 1.") && !strings.HasPrefix(v, "OpenSSL 0.")
	}
	if !ok {
		missing(t, "OpenSSL 3 is not on PATH")
	}
	return p
}

// FindOpenJPEG returns the path of one OpenJPEG program (opj_compress,
// opj_decompress, opj_dump) from PATH, and false when it is not there: for a
// test that checks against OpenJPEG where it is installed and against a
// recorded digest where it is not.
func FindOpenJPEG(program string) (string, bool) {
	return find("", program)
}

// OpenJPEG is FindOpenJPEG for a test that needs the program: it skips the
// test when the program is not on PATH (fails it where RequireVar is set).
// Put /opt/homebrew/bin first on PATH on a Mac with Anaconda, whose old
// OpenJPEG gets HTJ2K wrong.
func OpenJPEG(t testing.TB, program string) string {
	t.Helper()
	p, ok := FindOpenJPEG(program)
	if !ok {
		missing(t, "OpenJPEG's %s is not on PATH", program)
	}
	return p
}

// FFmpeg returns the path of ffmpeg or ffprobe, from GODICOM_FFMPEG_BIN or
// PATH, and skips the test when it is not there. ffmpeg writes the test
// streams of the video checks (with libx264 and libx265) and ffprobe and
// its framemd5 output are what the video readers are compared with; neither
// is ever linked.
func FFmpeg(t testing.TB, program string) string {
	t.Helper()
	p, ok := find(os.Getenv("GODICOM_FFMPEG_BIN"), program)
	if !ok {
		missing(t, "%s is not installed, and GODICOM_FFMPEG_BIN does not hold it", program)
	}
	return p
}
