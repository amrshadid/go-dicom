package capture_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/capture"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

func writeFile(t *testing.T, name string, ds *dataset.Dataset) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return path
}

// objects are one of each SOP class, with the samples they were made from.
type object struct {
	name    string
	ds      *dataset.Dataset
	samples []byte // all the frames, as pydicom gives pixel_array
	frames  int
}

func objects(t *testing.T) []object {
	t.Helper()
	src := []*dataset.Dataset{source()}
	var out []object

	g := gray8(7, 5, 0)
	ds, err := capture.FromImages([]image.Image{g}, src, opts())
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, object{"single", ds, g.Pix, 1})

	var bits []byte
	frame := []byte{1, 0, 1, 1, 0, 0, 0, 1, 1, 0, 0, 0, 1, 1, 1, 0}
	bits = append(append(bits, frame...), frame...)
	ds, err = capture.FromSamples(capture.Samples{Rows: 4, Columns: 4, SamplesPerPixel: 1, BitsAllocated: 1,
		Photometric: "MONOCHROME2", Frames: [][]byte{frame, frame}}, src, opts())
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, object{"bit", ds, bits, 2})

	g1, g2 := gray8(7, 5, 0), gray8(7, 5, 9)
	ds, err = capture.FromImages([]image.Image{g1, g2}, src, opts())
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, object{"byte", ds, append(append([]byte{}, g1.Pix...), g2.Pix...), 2})

	w := image.NewGray16(image.Rect(0, 0, 3, 2))
	var wordBytes []byte
	for i := 0; i < 6; i++ {
		v := uint16(i*9000 + 7)
		w.SetGray16(i%3, i/3, color.Gray16{Y: v})
		wordBytes = append(wordBytes, byte(v), byte(v>>8))
	}
	ds, err = capture.FromImages([]image.Image{w, w, w}, src, opts())
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, object{"word", ds, append(append(append([]byte{}, wordBytes...), wordBytes...), wordBytes...), 3})

	c1, c2 := rgb8(5, 4, 0), rgb8(5, 4, 20)
	var colors []byte
	for _, c := range []*image.RGBA{c1, c2} {
		for y := 0; y < 4; y++ {
			for x := 0; x < 5; x++ {
				p := c.RGBAAt(x, y)
				colors = append(colors, p.R, p.G, p.B)
			}
		}
	}
	o := opts()
	o.FrameTime = 33.3
	ds, err = capture.FromImages([]image.Image{c1, c2}, src, o)
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, object{"color", ds, colors, 2})
	return out
}

// withoutLateralityDemand drops the verifier's demand for Laterality of every
// object: PS3.3 C.7.3.1 requires it only for a paired body part and PS3.5 7.4
// forbids it otherwise (upstream-bugs U16).
func withoutLateralityDemand(errs []string) []string {
	var out []string
	for _, e := range errs {
		if strings.Contains(e, "Laterality") && strings.Contains(e, "Type 2C") {
			continue
		}
		out = append(out, e)
	}
	return out
}

// TestEverySOPClassVerifiesWithDciodvfy: each of the five SC IODs, written
// from sources, has no error from David Clunie's verifier.
func TestEverySOPClassVerifiesWithDciodvfy(t *testing.T) {
	outsidetools.Dciodvfy(t)
	for _, o := range objects(t) {
		result := outsidetools.Verify(t, writeFile(t, o.name+".dcm", o.ds))
		if !result.Known {
			t.Fatalf("%s: dciodvfy does not know the IOD: %s", o.name, result.Output)
		}
		errs := withoutLateralityDemand(result.Errors)
		if len(errs) != 0 {
			t.Errorf("%s: dciodvfy:\n%s", o.name, strings.Join(errs, "\n"))
		}
		for _, w := range result.Warnings {
			t.Logf("%s: %s", o.name, w)
		}
	}
	// A JPEG, and one made from nothing.
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, rgb8(16, 8, 1), nil); err != nil {
		t.Fatal(err)
	}
	ds, err := capture.FromJPEG([][]byte{jb.Bytes()}, nil, opts())
	if err != nil {
		t.Fatal(err)
	}
	result := outsidetools.Verify(t, writeFile(t, "jpeg.dcm", ds))
	for _, e := range withoutLateralityDemand(result.Errors) {
		t.Errorf("jpeg, from nothing: %s", e)
	}
}

const pixelProbe = `
import sys, json, hashlib
import pydicom
def ptr(ds):
    if "FrameIncrementPointer" not in ds:
        return []
    v = ds.FrameIncrementPointer
    return [int(x) for x in (v if hasattr(v, '__iter__') else [v])]
ds = pydicom.dcmread(sys.argv[1])
a = ds.pixel_array
print(json.dumps({
    "class": str(ds.SOPClassUID),
    "frames": int(getattr(ds, "NumberOfFrames", 1)),
    "shape": list(a.shape),
    "bytes": hashlib.sha256(a.astype(a.dtype.newbyteorder("<")).tobytes()).hexdigest(),
    "pointer": ptr(ds),
    "burned": str(ds.get("BurnedInAnnotation", "")),
}))
`

// TestPydicomReadsTheSamplesBack: pydicom's pixel_array of each object is the
// samples it was made from, exactly.
func TestPydicomReadsTheSamplesBack(t *testing.T) {
	python, _ := outsidetools.Python(t)
	for _, o := range objects(t) {
		path := writeFile(t, o.name+".dcm", o.ds)
		var got struct {
			Class   string
			Frames  int
			Shape   []int
			Bytes   string
			Pointer []int
			Burned  string
		}
		if err := json.Unmarshal([]byte(outsidetools.RunPython(t, python, pixelProbe, path)), &got); err != nil {
			t.Fatal(err)
		}
		if got.Frames != o.frames {
			t.Errorf("%s: pydicom says %d frames, want %d", o.name, got.Frames, o.frames)
		}
		// pydicom unpacks 1-bit samples to one byte each, as they were given.
		sum := sha256.Sum256(o.samples)
		if got.Bytes != hex.EncodeToString(sum[:]) {
			t.Errorf("%s: pixel_array %v differs from the samples it was made from", o.name, got.Shape)
		}
		if o.frames > 1 && (len(got.Pointer) != 1 || got.Burned != "NO") {
			t.Errorf("%s: pointer %v burned in %q", o.name, got.Pointer, got.Burned)
		}
	}
}

// TestDcmtkRendersWhatWasWritten: dcm2pnm writes a PNM of the 8-bit gray and
// the RGB files whose pixels are the image's.
func TestDcmtkRendersWhatWasWritten(t *testing.T) {
	dcm2pnm := outsidetools.Dcmtk(t, "dcm2pnm")
	g := gray8(7, 5, 0)
	c := rgb8(5, 4, 0)
	for name, c := range map[string]struct {
		img   image.Image
		want  []byte
		magic string
	}{
		"gray": {g, g.Pix, "P5"},
		"rgb":  {c, rgbBytes(c), "P6"},
	} {
		ds, err := capture.FromImages([]image.Image{c.img}, nil, opts())
		if err != nil {
			t.Fatal(err)
		}
		in := writeFile(t, name+".dcm", ds)
		out := filepath.Join(t.TempDir(), name+".pnm")
		if b, err := exec.Command(dcm2pnm, "+op", in, out).CombinedOutput(); err != nil {
			t.Fatalf("dcm2pnm %s: %v\n%s", name, err, b)
		}
		pnm, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(pnm), c.magic) {
			t.Fatalf("%s: not a %s", name, c.magic)
		}
		if !bytes.HasSuffix(pnm, c.want) {
			t.Errorf("%s: the PNM does not end with the image's samples", name)
		}
	}
}

func rgbBytes(c *image.RGBA) []byte {
	var out []byte
	b := c.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := c.RGBAAt(x, y)
			out = append(out, p.R, p.G, p.B)
		}
	}
	return out
}

// TestReadMatchesPydicomOnTheCorpus: for every Secondary Capture file in
// pydicom's test files, the frame count and the Frame Increment Pointer of
// Read are pydicom's.
func TestReadMatchesPydicomOnTheCorpus(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("GODICOM_PYDICOM_DATA is not set")
	}
	python, _ := outsidetools.Python(t)
	files, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	sort.Strings(files)
	type probe struct {
		Frames  int
		Pointer []int
	}
	const script = `
import sys, json, pydicom
def ptr(ds):
    if "FrameIncrementPointer" not in ds:
        return []
    v = ds.FrameIncrementPointer
    return [int(x) for x in (v if hasattr(v, '__iter__') else [v])]
out = {}
for p in sys.argv[1:]:
    try:
        ds = pydicom.dcmread(p, stop_before_pixels=True)
    except Exception:
        continue
    if str(getattr(ds, "SOPClassUID", "")).startswith("1.2.840.10008.5.1.4.1.1.7"):
        out[p] = {"Frames": int(getattr(ds, "NumberOfFrames", 1) or 1),
                  "Pointer": ptr(ds)}
print(json.dumps(out))
`
	var want map[string]probe
	if err := json.Unmarshal([]byte(outsidetools.RunPython(t, python, script, files...)), &want); err != nil {
		t.Fatal(err)
	}
	if len(want) < 10 {
		t.Fatalf("only %d Secondary Capture files in the corpus", len(want))
	}
	for path, w := range want {
		df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
			continue
		}
		info, err := capture.Read(df.GetDataset())
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
			continue
		}
		if info.Frames != w.Frames {
			t.Errorf("%s: %d frames, pydicom says %d", filepath.Base(path), info.Frames, w.Frames)
		}
		var got []int
		for _, p := range info.FrameIncrementPointer {
			got = append(got, int(uint32(p)))
		}
		if fmt.Sprint(got) != fmt.Sprint(w.Pointer) {
			t.Errorf("%s: Frame Increment Pointer %v, pydicom says %v", filepath.Base(path), got, w.Pointer)
		}
	}
	t.Logf("%d Secondary Capture files read", len(want))
}
