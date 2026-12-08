package cli

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// runShowDcmdump runs `show -format dcmdump` on a file.
func runShowDcmdump(t *testing.T, path string, long bool) string {
	t.Helper()
	var out bytes.Buffer
	if err := writeDcmdump(&out, path, long); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out.String()
}

// The output of show -format dcmdump equals dcmdump -q on every file of the
// pydicom corpus that dcmdump reads, with values cut as dcmdump cuts them and,
// with -long, whole as its +L prints them.
func TestShowDcmdumpEqualsDcmdumpOnTheCorpus(t *testing.T) {
	dir := outsidetools.PydicomDataDir()
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	dcmdump := requireDcmdump370(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	compared := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		for _, long := range []bool{false, true} {
			args := []string{"-q", path}
			if long {
				args = []string{"-q", "+L", path}
			}
			want, err := exec.Command(dcmdump, args...).Output()
			if err != nil {
				break // dcmdump cannot read it: a damaged file, or not DICOM
			}
			got := runShowDcmdump(t, path, long)
			if got != string(want) {
				t.Errorf("%s (long=%v) differs from dcmdump:\n%s", entry.Name(), long, firstDifference(string(want), got))
			}
			compared++
		}
	}
	if compared == 0 {
		t.Fatal("dcmdump read no file of the corpus")
	}
	t.Logf("%d comparisons made", compared)
}

// requireDcmdump370 is the dcmdump to compare with: GODICOM_DCMDUMP, or the
// one on the path. show -format dcmdump follows dcmdump 3.7.0, built without
// DCMTK's private tag dictionary (its default), and an older dcmdump prints
// other names (Ethnic Group not yet retired) and other value forms, so the
// test skips for one; scripts/tools/install-dcmtk.sh builds the 3.7.0 one.
func requireDcmdump370(t *testing.T) string {
	t.Helper()
	dcmdump := os.Getenv("GODICOM_DCMDUMP")
	if dcmdump == "" {
		var err error
		if dcmdump, err = exec.LookPath("dcmdump"); err != nil {
			t.Skip("dcmdump is not installed")
		}
	}
	out, err := exec.Command(dcmdump, "--version").Output()
	if err != nil {
		t.Fatalf("%s --version: %v", dcmdump, err)
	}
	var major, minor, patch int
	first := strings.SplitN(string(out), "\n", 2)[0]
	if i := strings.Index(first, " v"); i < 0 {
		t.Skipf("cannot read the version of %s from %q", dcmdump, first)
	} else if _, err := fmt.Sscanf(first[i+2:], "%d.%d.%d", &major, &minor, &patch); err != nil {
		t.Skipf("cannot read the version of %s from %q", dcmdump, first)
	}
	if major*10000+minor*100+patch < 30700 {
		t.Skipf("%s is dcmdump %d.%d.%d; show -format dcmdump follows 3.7.0 (scripts/tools/install-dcmtk.sh builds it)", dcmdump, major, minor, patch)
	}
	return dcmdump
}

// firstDifference shows the first line two texts differ at.
func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return "line " + itoa(int64(i+1)) + "\n  dcmdump: " + a + "\n  ours:    " + b
		}
	}
	return ""
}

// The cuts below were read off dcmdump on elements built for the purpose: a
// value is cut where the next would pass 70 characters, with room kept for the
// "..." unless it is the last, which is dropped without it.
func TestDcmdumpValuesAreCutWhereDcmdumpCutsThem(t *testing.T) {
	p := &dcmdumpPrinter{}
	words := func(n int, w uint16) []byte {
		b := make([]byte, 0, 2*n)
		for i := 0; i < n; i++ {
			b = binary.LittleEndian.AppendUint16(b, w)
		}
		return b
	}
	repeat := func(n int, v string) string { return strings.TrimSuffix(strings.Repeat(v+`\`, n), `\`) }
	for _, c := range []struct {
		name string
		got  string
		want string
	}{
		{"US 14 values", p.numbers("US", words(14, 0xFFFF)), repeat(11, "65535") + "..."},
		{"US 12, the last dropped", p.numbers("US", words(12, 0xFFFF)), repeat(11, "65535")},
		{"US 11 and a small last", p.numbers("US", append(words(11, 0xFFFF), 1, 0)), repeat(11, "65535") + `\1`},
		{"OW 14 whole", p.hex(words(14, 0xCDAB), 2), repeat(14, "cdab")},
		{"OW 15 cut", p.hex(words(15, 0xCDAB), 2), repeat(13, "cdab") + "..."},
		{"OB 24 cut", p.hex(bytes.Repeat([]byte{0xAB}, 24), 1), repeat(22, "ab") + "..."},
		{"OB 22 whole", p.hex(bytes.Repeat([]byte{0xAB}, 22), 1), repeat(22, "ab")},
	} {
		if c.got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, c.got, c.want)
		}
	}
	long := &dcmdumpPrinter{long: true}
	if got := long.hex(bytes.Repeat([]byte{0xAB}, 30), 1); got != repeat(30, "ab") {
		t.Errorf("-long cut a value: %s", got)
	}
}

// Floats are printed with the digits DCMTK uses, which are not the shortest
// that read back for a 32-bit float.
func TestDcmdumpFloats(t *testing.T) {
	p := &dcmdumpPrinter{}
	f32 := func(vs ...float32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		return b
	}
	f64 := func(vs ...float64) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
		}
		return b
	}
	for _, c := range []struct{ got, want string }{
		{p.floats(f32(0.1, 1, 1e10), 4), `0.100000001\1\1e+10`},
		{p.floats(f32(float32(math.NaN()), float32(math.Inf(1))), 4), `nan\inf`},
		{p.floats(f64(0.1, 1e15, 1e16, 1.5e-5), 8), `0.1\1000000000000000\1e+16\1.5e-05`},
		{p.floats(f64(221.36400640010834), 8), `221.36400640010834`},
		{p.floats(f64(12345678901234567), 8), `12345678901234568`},
	} {
		if c.got != c.want {
			t.Errorf("got %s, want %s", c.got, c.want)
		}
	}
}

// The flag is the only thing that changes what show prints.
func TestShowFormatIsRefusedWhereItMeansNothing(t *testing.T) {
	for _, args := range [][]string{
		{"-format", "dcmtk", "x.dcm"},
		{"-long", "x.dcm"},
		{"-format", "dcmdump", "--json", "x.dcm"},
		{"-format", "dcmdump", "--top", "x.dcm"},
		{"-format", "dcmdump", "x.dcm::PatientName"},
	} {
		path := filepath.Join(t.TempDir(), "x.dcm")
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		args[len(args)-1] = strings.Replace(args[len(args)-1], "x.dcm", path, 1)
		if err := (&ShowCommand{out: &bytes.Buffer{}}).Execute(args); err == nil {
			t.Errorf("show %v was accepted", args)
		}
	}
}
