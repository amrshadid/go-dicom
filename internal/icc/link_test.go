package icc_test

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/internal/icctest"
)

// linkicc runs Little CMS's linkicc on the profiles, relative colorimetric,
// with flags, and returns the device link or abstract profile it writes.
func linkicc(t *testing.T, dir, name string, flags []string, profiles ...string) []byte {
	t.Helper()
	tool, err := exec.LookPath("linkicc")
	if err != nil {
		t.Skip("linkicc (Little CMS) is not installed")
	}
	out := filepath.Join(dir, name)
	args := append([]string{"-t1", "-o" + out}, flags...)
	if b, err := exec.Command(tool, append(args, profiles...)...).CombinedOutput(); err != nil {
		t.Fatalf("linkicc %v: %v\n%s", profiles, err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// transiccLink runs transicc through a device link or abstract profile.
func transiccLink(t *testing.T, tool, link string, lines []string) []float64 {
	t.Helper()
	cmd := exec.Command(tool, "-l"+link, "-c0", "-n")
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("transicc -l %s: %v", link, err)
	}
	var vals []float64
	for _, line := range strings.Split(string(out), "\n") {
		var row []float64
		for _, f := range strings.Fields(line) {
			var v float64
			if _, err := fmt.Sscan(f, &v); err != nil {
				row = nil
				break
			}
			row = append(row, v)
		}
		vals = append(vals, row...)
	}
	return vals
}

// builtinFile writes a built-in profile to dir.
func builtinFile(t *testing.T, dir string, space icc.Space, gray bool) string {
	t.Helper()
	path := filepath.Join(dir, fmt.Sprintf("%s-%v.icc", space, gray))
	if err := os.WriteFile(path, icc.Builtin(space, gray), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestLinksAgainstLittleCMS: device links Little CMS's linkicc makes, of
// lutAtoBType (version 4) and lut16Type (version 2), RGB and gray, and an
// abstract profile of CIELAB to CIELAB (sRGB's output read as Adobe RGB's
// input, a large change of saturation), take values to what transicc
// gives through the same profile.
func TestLinksAgainstLittleCMS(t *testing.T) {
	tool, err := exec.LookPath("transicc")
	if err != nil {
		t.Skip("transicc (Little CMS) is not installed")
	}
	dir := t.TempDir()
	srgb, adobe := builtinFile(t, dir, icc.SRGB, false), builtinFile(t, dir, icc.AdobeRGB, false)
	srgbGray, rommGray := builtinFile(t, dir, icc.SRGB, true), builtinFile(t, dir, icc.ROMMRGB, true)
	steps := []float64{0, 37, 90, 128, 171, 222, 255}
	var rgb [][3]float64
	for _, r := range steps {
		for _, g := range steps {
			for _, b := range steps {
				rgb = append(rgb, [3]float64{r, g, b})
			}
		}
	}
	for _, c := range []struct {
		name     string
		flags    []string
		profiles []string
		gray     bool
		class    string
	}{
		{"RGB link, version 4", nil, []string{srgb, adobe}, false, "link"},
		{"RGB link, version 2", []string{"-r2.1"}, []string{srgb, adobe}, false, "link"},
		{"gray link", nil, []string{srgbGray, rommGray}, true, "link"},
		{"abstract", []string{"-x"}, []string{"*Lab", srgb, adobe, "*Lab"}, false, "abst"},
		{"abstract, version 2", []string{"-x", "-r2.1"}, []string{"*Lab2", srgb, adobe, "*Lab2"}, false, "abst"},
	} {
		data := linkicc(t, dir, strings.ReplaceAll(c.name, " ", "_")+".icc", c.flags, c.profiles...)
		if got := string(data[12:16]); got != c.class {
			t.Fatalf("%s: linkicc made a profile of class %q", c.name, got)
		}
		path := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "_")+".icc")
		l, err := icc.ParseLink(data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var lines []string
		var ins [][3]float64
		switch {
		case c.class == "abst":
			// Lab in and out: through XYZ here.
			for _, v := range rgb {
				lab := [3]float64{v[0] * 100 / 255, v[1] - 128, v[2] - 128}
				ins = append(ins, lab)
				lines = append(lines, fmt.Sprintf("%g %g %g", lab[0], lab[1], lab[2]))
			}
		case c.gray:
			for g := 0; g <= 255; g += 5 {
				ins = append(ins, [3]float64{float64(g)})
				lines = append(lines, fmt.Sprint(g))
			}
		default:
			ins = rgb
			for _, v := range rgb {
				lines = append(lines, fmt.Sprintf("%g %g %g", v[0], v[1], v[2]))
			}
		}
		n := 3
		if c.gray {
			n = 1
		}
		want := transiccLink(t, tool, path, lines)
		if len(want) != n*len(ins) {
			t.Fatalf("%s: transicc gave %d values for %d colors", c.name, len(want), len(ins))
		}
		worst := 0.0
		for i, v := range ins {
			var got [3]float64
			if c.class == "abst" {
				got = icc.XYZToLab(l.XYZ(icc.LabToXYZ(v)))
			} else {
				got = l.Device([3]float64{v[0] / 255, v[1] / 255, v[2] / 255})
				for k := range got {
					got[k] *= 255
				}
			}
			for k := range n {
				worst = math.Max(worst, math.Abs(got[k]-want[n*i+k]))
			}
		}
		unit := "levels of 255"
		if c.class == "abst" {
			unit = "units of L*a*b*"
		}
		t.Logf("%s: within %.3g %s of transicc", c.name, worst, unit)
		if worst > 0.5 {
			t.Errorf("%s: %.3g %s from transicc", c.name, worst, unit)
		}
	}
}

// FuzzParseLink: no input makes ParseLink, or a link it returns, panic.
// The seeds are the table profiles made links of RGB to RGB and abstract
// profiles of XYZ to XYZ, their AToB0Tag kept.
func FuzzParseLink(f *testing.F) {
	for _, c := range tableProfiles {
		if c.gray {
			continue
		}
		link := icctest.WithClass(c.data(), "link")
		copy(link[20:24], "RGB ")
		f.Add(link)
		abstract := icctest.WithColorSpace(icctest.WithClass(c.data(), "abst"), "XYZ ")
		copy(abstract[20:24], "XYZ ")
		f.Add(abstract)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		l, err := icc.ParseLink(data)
		if err != nil {
			return
		}
		for _, v := range [][3]float64{{0, 0, 0}, {1, 1, 1}, {0.3, 0.6, 0.9}, {-1, 2, 0.5}} {
			if l.Abstract {
				l.XYZ(v)
			} else {
				l.Device(v)
			}
		}
	})
}

// TestParseLinkRefuses: a profile that describes colors is not a link, and
// a link of other spaces is refused as unsupported.
func TestParseLinkRefuses(t *testing.T) {
	rgb := icctest.Profile("RGB ", "link test")
	for name, data := range map[string][]byte{
		"a display profile": rgb,
		"a link of CMYK":    icctest.WithColorSpace(icctest.WithClass(rgb, "link"), "CMYK"),
	} {
		if _, err := icc.ParseLink(data); !errors.Is(err, icc.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := icc.ParseLink(icctest.WithClass(rgb, "link")); err == nil || !strings.Contains(err.Error(), "RGB ") {
		// The PCS field of a display profile is XYZ: an RGB to XYZ link.
		t.Errorf("a link to XYZ: %v", err)
	}
}
