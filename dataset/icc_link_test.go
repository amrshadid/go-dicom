package dataset_test

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// littleCMS runs one of Little CMS's programs and returns what it prints,
// skipping the test when the program is not installed.
func littleCMS(t *testing.T, program, stdin string, args ...string) string {
	t.Helper()
	tool, err := exec.LookPath(program)
	if err != nil {
		t.Skipf("%s (Little CMS) is not installed", program)
	}
	cmd := exec.Command(tool, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", program, args, err, out)
	}
	return string(out)
}

// numbers are the numbers of the lines of transicc's terse output.
func numbers(out string) []float64 {
	var vals []float64
	for _, line := range strings.Split(out, "\n") {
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

// lines prints triples, or single values, one a line.
func lines(v []float64, n int) string {
	var b strings.Builder
	for i := 0; i+n <= len(v); i += n {
		for k := range n {
			fmt.Fprintf(&b, "%.6f ", v[i+k])
		}
		b.WriteString("\n")
	}
	return b.String()
}

// TestICCAbstractAndDeviceLinkMatchLittleCMS: a picture converted into a
// color space through an abstract profile is what transicc gives for the
// three steps (the image's sRGB to CIELAB, the abstract profile, CIELAB to
// the color space), and a picture put through a device link what transicc
// gives through the link; both profiles are made by linkicc.
func TestICCAbstractAndDeviceLinkMatchLittleCMS(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	profile := func(space dataset.RenderColorSpace, gray bool) string {
		b, err := space.ICCProfile(gray)
		if err != nil {
			t.Fatal(err)
		}
		return write(fmt.Sprintf("%s-%v.icc", space, gray), b)
	}
	srgb, adobe := profile(dataset.RenderSRGB, false), profile(dataset.RenderAdobeRGB, false)
	grayFrom, grayTo := profile(dataset.RenderSRGB, true), profile(dataset.RenderROMMRGB, true)
	link, abstract, grayLink := filepath.Join(dir, "link.icc"), filepath.Join(dir, "abstract.icc"), filepath.Join(dir, "gray.icc")
	littleCMS(t, "linkicc", "", "-t1", "-r2.1", "-o"+link, srgb, adobe)
	littleCMS(t, "linkicc", "", "-t1", "-x", "-o"+abstract, "*Lab", srgb, adobe, "*Lab")
	littleCMS(t, "linkicc", "", "-t1", "-o"+grayLink, grayFrom, grayTo)
	read := func(path string) []byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	var px []byte
	var in []float64
	for _, r := range []int{0, 40, 96, 150, 201, 255} {
		for _, g := range []int{0, 63, 128, 190, 255} {
			for _, b := range []int{0, 85, 170, 255} {
				px = append(px, byte(r), byte(g), byte(b))
				in = append(in, float64(r), float64(g), float64(b))
			}
		}
	}
	img := picture{allocated: 8, stored: 8, samples: 3, photometric: "RGB", px: px}.dataset()
	check := func(name string, opts *dataset.RenderOptions, want []float64, tolerance float64) {
		t.Helper()
		pic, err := img.RenderFrame(0, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(want) != len(in) {
			t.Fatalf("%s: Little CMS gave %d values for %d", name, len(want), len(in))
		}
		worst := 0.0
		for i := 0; i < len(in)/3; i++ {
			r, g, b, _ := pic.At(i, 0).RGBA()
			for k, v := range []uint32{r >> 8, g >> 8, b >> 8} {
				worst = math.Max(worst, math.Abs(float64(v)-math.Round(want[3*i+k])))
			}
		}
		t.Logf("%s: within %g levels of Little CMS", name, worst)
		if worst > tolerance {
			t.Errorf("%s: %g levels from Little CMS", name, worst)
		}
	}

	check("device link after sRGB", &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB, ICCDeviceLink: read(link)},
		numbers(littleCMS(t, "transicc", lines(in, 3), "-l"+link, "-c0", "-n")), 1)
	check("device link alone", &dataset.RenderOptions{ICCDeviceLink: read(link)},
		numbers(littleCMS(t, "transicc", lines(in, 3), "-l"+link, "-c0", "-n")), 1)

	lab := numbers(littleCMS(t, "transicc", lines(in, 3), "-i"+srgb, "-o*Lab", "-t1", "-c0", "-n"))
	edited := numbers(littleCMS(t, "transicc", lines(lab, 3), "-l"+abstract, "-c0", "-n"))
	want := numbers(littleCMS(t, "transicc", lines(edited, 3), "-i*Lab", "-o"+adobe, "-t1", "-c0", "-n", "-s"))
	check("abstract into Adobe RGB", &dataset.RenderOptions{ColorSpace: dataset.RenderAdobeRGB, ICCAbstract: read(abstract)}, want, 1)

	// A grayscale picture through a gray device link.
	var grays []int
	var grayIn []float64
	for v := 0; v < 256; v += 3 {
		grays = append(grays, v)
		grayIn = append(grayIn, float64(v))
	}
	gray := picture{allocated: 16, stored: 8, photometric: "MONOCHROME2", px: words(grays...)}.dataset()
	pic, err := gray.RenderFrame(0, &dataset.RenderOptions{Range: &[2]float64{0, 255}, ICCDeviceLink: read(grayLink)})
	if err != nil {
		t.Fatal(err)
	}
	wantGray := numbers(littleCMS(t, "transicc", lines(grayIn, 1), "-l"+grayLink, "-c0", "-n"))
	worst := 0.0
	for i, w := range wantGray {
		worst = math.Max(worst, math.Abs(float64(pic.(*image.Gray).Pix[i])-math.Round(w)))
	}
	t.Logf("gray device link: within %g levels of Little CMS", worst)
	if worst > 1 || len(wantGray) != len(grays) {
		t.Errorf("gray device link: %g levels from Little CMS, %d values", worst, len(wantGray))
	}

	// What does not fit is an error that says so.
	for name, c := range map[string]struct {
		target *dataset.Dataset
		opts   *dataset.RenderOptions
		says   string
	}{
		"an abstract profile with no color space": {img, &dataset.RenderOptions{ICCAbstract: read(abstract)}, "color space"},
		"an RGB link for a grayscale picture":     {gray, &dataset.RenderOptions{ICCDeviceLink: read(link)}, "grayscale"},
		"a link given as the abstract":            {img, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB, ICCAbstract: read(link)}, "device link"},
		"an abstract given as the link":           {img, &dataset.RenderOptions{ICCDeviceLink: read(abstract)}, "abstract"},
	} {
		_, err := c.target.RenderFrame(0, c.opts)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
		var pe *dataset.ICCProfileError
		if name != "an abstract profile with no color space" && (!errors.As(err, &pe) || !errors.Is(err, dataset.ErrUnsupportedICCProfile)) {
			t.Errorf("%s: %v is not an unsupported *ICCProfileError", name, err)
		}
	}
}
