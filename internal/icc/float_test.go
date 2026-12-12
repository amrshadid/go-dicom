package icc_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/internal/icctest"
)

// transicc runs Little CMS's transicc from one space to another, relative
// colorimetric and unbounded, on lines of numbers, and returns the numbers
// it prints.
func transicc(t *testing.T, tool, from, to string, lines []string) []float64 {
	t.Helper()
	cmd := exec.Command(tool, "-i"+from, "-o"+to, "-t1", "-c0", "-n")
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("transicc %s to %s: %v", from, to, err)
	}
	var vals []float64
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		var row []float64
		for _, f := range fields {
			v, err := strconv.ParseFloat(f, 64)
			if err != nil {
				row = nil // the banner
				break
			}
			row = append(row, v)
		}
		vals = append(vals, row...)
	}
	return vals
}

// TestFloatTablesAgainstLittleCMS: each profile of floating point tables
// takes device values to the XYZ Little CMS's transicc gives, and XYZ,
// in its gamut and out of it, to the device values transicc gives. The
// test is skipped where transicc is not installed.
func TestFloatTablesAgainstLittleCMS(t *testing.T) {
	tool, err := exec.LookPath("transicc")
	if err != nil {
		t.Skip("transicc (Little CMS) is not installed")
	}
	dir := t.TempDir()
	for _, c := range []struct {
		name string
		data func() []byte
		gray bool
	}{
		{"float XYZ", icctest.FloatXYZ, false},
		{"float Lab", icctest.FloatLab, false},
		{"float gray Lab", icctest.FloatGrayLab, true},
	} {
		data := c.data()
		path := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "_")+".icc")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		p, err := icc.Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		// Device values: a grid of each channel, or every fifth gray. A
		// channel of 0 is left out of the grid: its way back crosses the
		// inverse power at 0, whose slope is infinite, where 32-bit and
		// 64-bit arithmetic part by more than they mean.
		var devs [][3]float64
		if c.gray {
			for g := 0; g <= 255; g += 5 {
				devs = append(devs, [3]float64{float64(g)})
			}
		} else {
			steps := []float64{12, 61, 110, 159, 208, 255}
			for _, r := range steps {
				for _, g := range steps {
					for _, b := range steps {
						devs = append(devs, [3]float64{r, g, b})
					}
				}
			}
			devs = append(devs, [3]float64{3, 7, 12}, [3]float64{200, 64, 9})
		}
		var lines []string
		for _, d := range devs {
			if c.gray {
				lines = append(lines, fmt.Sprintf("%g", d[0]))
			} else {
				lines = append(lines, fmt.Sprintf("%g %g %g", d[0], d[1], d[2]))
			}
		}
		want := transicc(t, tool, path, "*XYZ", lines)
		if len(want) != 3*len(devs) {
			t.Fatalf("%s: transicc gave %d values for %d colors", c.name, len(want), len(devs))
		}
		worstXYZ := 0.0
		var xyzs [][3]float64
		for i, d := range devs {
			got := p.ToXYZ([3]float64{d[0] / 255, d[1] / 255, d[2] / 255})
			xyzs = append(xyzs, got)
			for k := range 3 {
				worstXYZ = math.Max(worstXYZ, math.Abs(got[k]-want[3*i+k]/100))
			}
		}

		// Back: the XYZ of each, and some outside the gamut.
		xyzs = append(xyzs, [3]float64{0.3, 0.4, 0.5}, [3]float64{0.9, 0.2, 0.05}, [3]float64{0.05, 0.02, 0.6})
		lines = lines[:0]
		for _, x := range xyzs {
			lines = append(lines, fmt.Sprintf("%.6f %.6f %.6f", 100*x[0], 100*x[1], 100*x[2]))
		}
		n := 3
		if c.gray {
			n = 1
		}
		want = transicc(t, tool, "*XYZ", path, lines)
		if len(want) != n*len(xyzs) {
			t.Fatalf("%s: transicc gave %d values for %d colors", c.name, len(want), len(xyzs))
		}
		worstDev := 0.0
		for i, x := range xyzs {
			got := p.FromXYZ(x)
			for k := range n {
				worstDev = math.Max(worstDev, math.Abs(got[k]*255-want[n*i+k]))
			}
		}
		t.Logf("%s: XYZ within %.2g of Little CMS, device values within %.2g of 255", c.name, worstXYZ, worstDev)
		// Little CMS evaluates in 32-bit floats.
		if worstXYZ > 1e-5 || worstDev > 0.01 {
			t.Errorf("%s: XYZ off by %g, device values by %g of 255", c.name, worstXYZ, worstDev)
		}
	}
}

// TestFloatTablesBounded: a floating point table that names one large
// element many times is refused before it allocates for each naming, and
// one of more elements than a profile has is refused.
func TestFloatTablesBounded(t *testing.T) {
	// A table element of 40 points along each of three inputs.
	clut := []byte("clut\x00\x00\x00\x00\x00\x03\x00\x03")
	clut = append(clut, 40, 40, 40, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	clut = append(clut, make([]byte, 4*3*40*40*40)...)
	const names = 200
	tag := []byte("mpet\x00\x00\x00\x00\x00\x03\x00\x03")
	tag = binary.BigEndian.AppendUint32(tag, names)
	for range names {
		tag = binary.BigEndian.AppendUint32(tag, uint32(16+8*names))
		tag = binary.BigEndian.AppendUint32(tag, uint32(len(clut)))
	}
	tag = append(tag, clut...)
	profile := icc.Assemble(0x04300000, "scnr", "RGB ", "XYZ ", []icc.Tag{{Sig: "D2B0", Data: tag}})
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	_, err := icc.Parse(profile)
	runtime.ReadMemStats(&m1)
	if err == nil {
		t.Error("a table naming one element 200 times was read")
	}
	if grown := m1.TotalAlloc - m0.TotalAlloc; grown > 16<<20 {
		t.Errorf("refusing it allocated %d bytes", grown)
	}

	// More elements than are read: one matrix, named 300 times.
	matf := []byte("matf\x00\x00\x00\x00\x00\x03\x00\x03")
	matf = append(matf, make([]byte, 4*12)...)
	tag = []byte("mpet\x00\x00\x00\x00\x00\x03\x00\x03")
	tag = binary.BigEndian.AppendUint32(tag, 300)
	for range 300 {
		tag = binary.BigEndian.AppendUint32(tag, uint32(16+8*300))
		tag = binary.BigEndian.AppendUint32(tag, uint32(len(matf)))
	}
	tag = append(tag, matf...)
	_, err = icc.Parse(icc.Assemble(0x04300000, "scnr", "RGB ", "XYZ ", []icc.Tag{{Sig: "D2B0", Data: tag}}))
	if !errors.Is(err, icc.ErrUnsupported) {
		t.Errorf("a table of 300 elements: %v", err)
	}
}
