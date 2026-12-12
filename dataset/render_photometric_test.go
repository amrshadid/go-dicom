package dataset_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// retiredImage is an 8-bit image of rows by columns in the photometric
// interpretation given, of samples samples a pixel stored as pixels holds
// them.
func retiredImage(rows, columns, samples int, photometric string, pixels []byte) *dataset.Dataset {
	ds := dataset.NewDataset()
	us := func(t tag.Tag, v int) { _ = ds.Add(dataelem.NewDataElement(t, dataelem.US, uint16(v))) }
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7\x00"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.8.498.71\x00"))
	us(tag.New(0x0028, 0x0002), samples)
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, photometric))
	if samples > 1 {
		us(tag.New(0x0028, 0x0006), 0)
	}
	us(tag.New(0x0028, 0x0010), rows)
	us(tag.New(0x0028, 0x0011), columns)
	us(tag.New(0x0028, 0x0100), 8)
	us(tag.New(0x0028, 0x0101), 8)
	us(tag.New(0x0028, 0x0102), 7)
	us(tag.New(0x0028, 0x0103), 0)
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, pixels))
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	return ds
}

// pattern is n bytes that run through every value in steps that differ by
// position.
func pattern(n, seed int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte((i*seed + i*i/7 + seed*13) % 256)
	}
	return out
}

// palettes adds Palette Color Lookup Tables of 256 16-bit entries.
func palettes(ds *dataset.Dataset) {
	for c := range 3 {
		descriptor := make([]byte, 6)
		binary.LittleEndian.PutUint16(descriptor, 256)
		binary.LittleEndian.PutUint16(descriptor[4:], 16)
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1101+uint16(c)), dataelem.US, descriptor))
		data := make([]byte, 512)
		for i := range 256 {
			binary.LittleEndian.PutUint16(data[i*2:], uint16((i*(c+3)*37)%256)<<8|0x80)
		}
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1201+uint16(c)), dataelem.OW, data))
	}
}

// dcmtkPicture is what DCMTK's dcm2img makes of ds, as PNG.
func dcmtkPicture(t *testing.T, dcm2img string, ds *dataset.Dataset) image.Image {
	t.Helper()
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.dcm"), filepath.Join(dir, "out.png")
	if err := filewriter.WriteFile(context.Background(), in, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if text, err := exec.Command(dcm2img, "+on", in, out).CombinedOutput(); err != nil {
		t.Fatalf("dcm2img: %v\n%s", err, text)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// largestDifference is the largest difference of a channel between two
// pictures of one size, over the pixels (counted row by row) skip does not
// leave out; skip may be nil.
func largestDifference(t *testing.T, a, b image.Image, skip func(i int) bool) int {
	t.Helper()
	if a.Bounds().Size() != b.Bounds().Size() {
		t.Fatalf("sizes %v and %v", a.Bounds(), b.Bounds())
	}
	most := 0
	for y := range a.Bounds().Dy() {
		for x := range a.Bounds().Dx() {
			if skip != nil && skip(y*a.Bounds().Dx()+x) {
				continue
			}
			r1, g1, b1, _ := a.At(a.Bounds().Min.X+x, a.Bounds().Min.Y+y).RGBA()
			r2, g2, b2, _ := b.At(b.Bounds().Min.X+x, b.Bounds().Min.Y+y).RGBA()
			for _, d := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
				most = max(most, d, -d)
			}
		}
	}
	return most
}

// TestRetiredColorMatchesDCMTK: HSV, ARGB and YBR_PARTIAL_422, which the
// 1998 edition of PS3.3 defines and the current one retires, are drawn as
// DCMTK's dcm2img draws them. Where an ARGB pixel's alpha is 0 the 1998
// text shows the stored red, green and blue, and dcm2img draws black (its
// ARGB code is marked untested); those pixels are checked against the
// stored samples instead.
func TestRetiredColorMatchesDCMTK(t *testing.T) {
	dcm2img := outsidetools.Dcmtk(t, "dcm2img")
	const rows, columns = 16, 16
	argb := pattern(rows*columns*4, 5)
	for i := 0; i < len(argb); i += 4 {
		if (i/4)%3 != 0 {
			argb[i] = 0 // the stored color shows where alpha is 0
		}
	}
	argbImage := retiredImage(rows, columns, 4, "ARGB", argb)
	palettes(argbImage)
	stored := func(i int) bool { return argb[i*4] == 0 }
	cases := []struct {
		name string
		ds   *dataset.Dataset
		tol  int
		skip func(i int) bool
	}{
		{"HSV", retiredImage(rows, columns, 3, "HSV", pattern(rows*columns*3, 3)), 1, nil},
		// DCMTK truncates, and rounds the inverse to four places; the
		// inverse here is the 1998 equations' own.
		{"YBR_PARTIAL_422", retiredImage(rows, columns, 3, "YBR_PARTIAL_422", pattern(rows*columns*2, 7)), 2, nil},
		{"ARGB", argbImage, 0, stored},
	}
	for _, c := range cases {
		ours, err := c.ds.RenderFrame(0, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		d := largestDifference(t, ours, dcmtkPicture(t, dcm2img, c.ds), c.skip)
		t.Logf("%s: largest difference from dcm2img %d", c.name, d)
		if d > c.tol {
			t.Errorf("%s: a channel differs from dcm2img by %d, more than %d", c.name, d, c.tol)
		}
		if c.name != "ARGB" {
			continue
		}
		for i := range rows * columns {
			if !stored(i) {
				continue
			}
			r, g, b, _ := ours.At(i%columns, i/columns).RGBA()
			if got := [3]byte{byte(r >> 8), byte(g >> 8), byte(b >> 8)}; got != [3]byte(argb[i*4+1:i*4+4]) {
				t.Fatalf("ARGB pixel %d of alpha 0: %v, want the stored %v", i, got, argb[i*4+1:i*4+4])
			}
		}
	}
}

// TestCMYKMatchesPillow: CMYK, which the 1998 edition defines without a
// conversion, is drawn as Pillow converts it, red = (1 - C)(1 - K). DCMTK
// subtracts instead (red = 1 - C - K); the difference is logged.
func TestCMYKMatchesPillow(t *testing.T) {
	python := outsidetools.PythonWith(t, "PIL")
	const rows, columns = 16, 16
	samples := pattern(rows*columns*4, 11)
	ds := retiredImage(rows, columns, 4, "CMYK", samples)
	ours, err := ds.RenderFrame(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(t.TempDir(), "cmyk")
	if err := os.WriteFile(raw, samples, 0o644); err != nil {
		t.Fatal(err)
	}
	script := `import sys
from PIL import Image
img = Image.frombytes("CMYK", (int(sys.argv[2]), int(sys.argv[3])), open(sys.argv[1], "rb").read()).convert("RGB")
sys.stdout.write(img.tobytes().hex())`
	out := strings.TrimSpace(outsidetools.RunPython(t, python, script, raw, fmt.Sprint(columns), fmt.Sprint(rows)))
	most := 0
	for i := range rows * columns {
		for c := range 3 {
			var want int
			if _, err := fmt.Sscanf(out[(i*3+c)*2:(i*3+c)*2+2], "%02x", &want); err != nil {
				t.Fatal(err)
			}
			r, g, b, _ := ours.At(i%columns, i/columns).RGBA()
			got := int([]uint32{r, g, b}[c] >> 8)
			most = max(most, got-want, want-got)
		}
	}
	t.Logf("CMYK: largest difference from Pillow %d", most)
	if most > 1 {
		t.Errorf("CMYK differs from Pillow by %d", most)
	}
	if dcm2img, err := exec.LookPath("dcm2img"); err == nil {
		t.Logf("CMYK: largest difference from dcm2img, which subtracts, %d", largestDifference(t, ours, dcmtkPicture(t, dcm2img, ds), nil))
	}
}

// TestPartial420OutsideAVideo: YBR_PARTIAL_420 samples held natively, which
// PS3.5 8.2 keeps for video, are drawn by the partial range equations, as
// YBR_PARTIAL_422 is, with a warning and not a refusal.
func TestPartial420OutsideAVideo(t *testing.T) {
	const rows, columns = 4, 8
	pairs := pattern(rows*columns*2, 9) // Y1 Y2 CB CR for each pair
	full := make([]byte, 0, rows*columns*3)
	for i := 0; i < len(pairs); i += 4 {
		full = append(full, pairs[i], pairs[i+2], pairs[i+3], pairs[i+1], pairs[i+2], pairs[i+3])
	}
	var warnings []string
	got, err := retiredImage(rows, columns, 3, "YBR_PARTIAL_420", full).RenderFrame(0,
		&dataset.RenderOptions{Warn: func(m string) { warnings = append(warnings, m) }})
	if err != nil {
		t.Fatal(err)
	}
	want, err := retiredImage(rows, columns, 3, "YBR_PARTIAL_422", pairs).RenderFrame(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := largestDifference(t, got, want, nil); d != 0 {
		t.Errorf("YBR_PARTIAL_420 differs from the same samples as YBR_PARTIAL_422 by %d", d)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "PS3.5 8.2") {
		t.Errorf("warnings %q", warnings)
	}
}

// wideImage is a grayscale image of one row of samples of bits bits
// allocated, stored bits stored and high bit high, signed or not, holding
// raw.
func wideImage(bits, stored, high int, signed bool, raw []byte) *dataset.Dataset {
	ds := retiredImage(1, len(raw)/(bits/8), 1, "MONOCHROME2", raw)
	for _, e := range []struct {
		t tag.Tag
		v int
	}{{tag.New(0x0028, 0x0100), bits}, {tag.New(0x0028, 0x0101), stored}, {tag.New(0x0028, 0x0102), high}} {
		ds.Remove(e.t)
		_ = ds.Add(dataelem.NewDataElement(e.t, dataelem.US, uint16(e.v)))
	}
	if signed {
		ds.Remove(tag.New(0x0028, 0x0103))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0103), dataelem.US, uint16(1)))
	}
	return ds
}

// TestWideSamplesMatchNumpy: samples of 24 to 64 bits allocated, signed or
// not, with unused bits above and below the stored ones, are read as numpy
// reads the same bytes, and windowed by LINEAR_EXACT (PS3.3 C.11.2.1.3.2)
// to the gray numpy works out from them.
func TestWideSamplesMatchNumpy(t *testing.T) {
	python := outsidetools.PythonWith(t, "numpy")
	script := `import sys
import numpy as np
bits, stored, high, signed = (int(v) for v in sys.argv[2:6])
center, width = float(sys.argv[6]), float(sys.argv[7])
raw = np.frombuffer(open(sys.argv[1], "rb").read(), dtype=np.uint8).reshape(-1, bits // 8)
word = np.zeros(len(raw), dtype=np.uint64)
for b in range(bits // 8):
    word |= raw[:, b].astype(np.uint64) << np.uint64(8 * b)
word >>= np.uint64(high + 1 - stored)
if stored < 64:
    word &= np.uint64((1 << stored) - 1)
values = word.astype(np.float64)
if signed:
    if stored == 64:
        values = word.view(np.int64).astype(np.float64)
    else:
        top = np.uint64(1 << (stored - 1))
        values = np.where(word & top, word.astype(np.float64) - float(1 << stored), values)
gray = np.clip(((values - center) / width + 0.5) * 255, 0, 255)
sys.stdout.write(" ".join(str(int(np.floor(g + 0.5))) for g in gray))`
	dir := t.TempDir()
	for _, c := range []struct {
		bits, stored, high int
		signed             bool
		center, width      float64
	}{
		{24, 24, 23, false, 1 << 23, 1 << 24},
		{24, 20, 21, true, 0, 1 << 20},
		{40, 40, 39, false, 1 << 39, 1 << 40},
		{48, 44, 45, true, 0, 1 << 44},
		{56, 56, 55, false, 1 << 55, 1 << 56},
		{64, 64, 63, false, 1 << 63, 1 << 64},
		{64, 64, 63, true, 0, 1 << 64},
		{64, 60, 61, true, 0, 1 << 60},
	} {
		raw := pattern(64*c.bits/8, c.bits+3)
		path := filepath.Join(dir, fmt.Sprintf("raw%d", c.bits))
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		signed := 0
		if c.signed {
			signed = 1
		}
		out := outsidetools.RunPython(t, python, script, path, fmt.Sprint(c.bits), fmt.Sprint(c.stored), fmt.Sprint(c.high),
			fmt.Sprint(signed), fmt.Sprint(c.center), fmt.Sprint(c.width))
		want := strings.Fields(out)
		img, err := wideImage(c.bits, c.stored, c.high, c.signed, raw).RenderFrame(0, &dataset.RenderOptions{
			Window: &dataset.Window{Center: c.center, Width: c.width, Function: "LINEAR_EXACT"}})
		if err != nil {
			t.Errorf("%d bits: %v", c.bits, err)
			continue
		}
		most := 0
		for i, w := range want {
			var n int
			_, _ = fmt.Sscan(w, &n)
			g, _, _, _ := img.At(i, 0).RGBA()
			most = max(most, int(g>>8)-n, n-int(g>>8))
		}
		name := fmt.Sprintf("%d bits allocated, %d stored, high bit %d, signed %v", c.bits, c.stored, c.high, c.signed)
		t.Logf("%s: largest difference from numpy %d", name, most)
		if len(want) != 64 || most > 1 {
			t.Errorf("%s: %d values, largest difference %d", name, len(want), most)
		}
	}
}

// TestRetiredAndWideFromFrames: the retired photometrics and samples of
// whole bytes past 4 are drawn the same read a frame at a time, in bands,
// as from the whole Pixel Data.
func TestRetiredAndWideFromFrames(t *testing.T) {
	argb := retiredImage(6, 8, 4, "ARGB", pattern(6*8*4, 7))
	palettes(argb)
	for name, ds := range map[string]*dataset.Dataset{
		"CMYK":            retiredImage(6, 8, 4, "CMYK", pattern(6*8*4, 5)),
		"ARGB":            argb,
		"HSV":             retiredImage(6, 8, 3, "HSV", pattern(6*8*3, 3)),
		"YBR_PARTIAL_422": retiredImage(6, 8, 3, "YBR_PARTIAL_422", pattern(6*8*2, 11)),
		"48 bits":         wideImage(48, 44, 45, true, pattern(64*6, 13)),
	} {
		whole, err := ds.RenderFrame(0, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		err = ds.RenderFramesFrom(memoryFrames{ds}, []int{0}, nil, func(_ int, img image.Image) error {
			b := whole.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					r1, g1, b1, _ := whole.At(x, y).RGBA()
					r2, g2, b2, _ := img.At(x, y).RGBA()
					if r1 != r2 || g1 != g2 || b1 != b2 {
						t.Fatalf("%s: pixel (%d, %d) differs read from frames", name, x, y)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Errorf("%s: RenderFramesFrom: %v", name, err)
		}
	}
}
