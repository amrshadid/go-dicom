package capture_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/capture"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagClass  = tag.New(0x0008, 0x0016)
	tagPixels = tag.New(0x7FE0, 0x0010)
	tagFrames = tag.New(0x0028, 0x0008)
)

func equipment() derive.Equipment {
	return derive.Equipment{Manufacturer: "go-dicom", ModelName: "capture", SoftwareVersions: "test", DeviceSerialNumber: "1"}
}

func opts() capture.Options {
	o := capture.Options{BurnedInAnnotation: "NO"}
	o.Equipment = equipment()
	return o
}

// source is a CT slice to derive from.
func source() *dataset.Dataset {
	ds := dataset.NewDataset()
	add := func(t tag.Tag, vr dataelem.VR, v string) { _ = ds.Add(dataelem.NewDataElement(t, vr, []byte(v))) }
	add(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane")
	add(tag.New(0x0010, 0x0020), dataelem.LO, "P-001")
	add(tag.New(0x0020, 0x000D), dataelem.UI, "1.2.826.0.1.3680043.8.498.1\x00")
	add(tag.New(0x0020, 0x000E), dataelem.UI, "1.2.826.0.1.3680043.8.498.2\x00")
	add(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2\x00")
	add(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.8.498.3\x00")
	return ds
}

func gray8(w, h int, seed byte) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i*7) + seed
	}
	return img
}

func rgb8(w, h int, seed byte) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{byte(x*40) + seed, byte(y*50) + seed, byte(x*y*9) + seed, 255})
		}
	}
	return img
}

func roundTrip(t *testing.T, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sc.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

func pixels(ds *dataset.Dataset) []byte {
	e, _ := ds.Get(tagPixels)
	b, _ := e.Bytes()
	return b
}

// TestTheSOPClassIsPickedFromTheSamples: one image is a Secondary Capture
// Image whatever it holds, several are the multi-frame class their samples
// fit, and the samples that fit none are refused with the reason.
func TestTheSOPClassIsPickedFromTheSamples(t *testing.T) {
	wide := image.NewGray16(image.Rect(0, 0, 3, 2))
	deep := image.NewRGBA64(image.Rect(0, 0, 3, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			deep.SetRGBA64(x, y, color.RGBA64{R: 0x1234, G: 0x8000, B: 0xFFFF, A: 0xFFFF})
		}
	}
	for _, c := range []struct {
		name   string
		images []image.Image
		class  string
	}{
		{"one gray", []image.Image{gray8(3, 2, 0)}, capture.SecondaryCaptureImage},
		{"one color", []image.Image{rgb8(3, 2, 0)}, capture.SecondaryCaptureImage},
		{"one deep color", []image.Image{deep}, capture.SecondaryCaptureImage},
		{"gray frames", []image.Image{gray8(3, 2, 0), gray8(3, 2, 1)}, capture.MultiFrameGrayscaleByteSC},
		{"word frames", []image.Image{wide, wide}, capture.MultiFrameGrayscaleWordSC},
		{"color frames", []image.Image{rgb8(3, 2, 0), rgb8(3, 2, 1)}, capture.MultiFrameTrueColorSC},
	} {
		ds, err := capture.FromImages(c.images, []*dataset.Dataset{source()}, opts())
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := ds.TextOrEmpty(tagClass); got != c.class {
			t.Errorf("%s: SOP class %s, want %s", c.name, got, c.class)
		}
	}
	_, err := capture.FromImages([]image.Image{deep, deep}, []*dataset.Dataset{source()}, opts())
	if err == nil || !strings.Contains(err.Error(), "no multi-frame Secondary Capture class holds 3 sample(s) of 16 bits") {
		t.Errorf("deep color frames: %v", err)
	}
}

// TestSingleBitFramesArePacked: 1-bit samples, one to a byte as given, are
// packed with the first sample in the least significant bit and the frames
// one after the other (PS3.5 8.1.1).
func TestSingleBitFramesArePacked(t *testing.T) {
	frame := []byte{1, 0, 1, 1, 0, 0, 0, 1, 1, 0, 0, 0} // 4x3
	ds, err := capture.FromSamples(capture.Samples{Rows: 3, Columns: 4, SamplesPerPixel: 1, BitsAllocated: 1,
		Photometric: "MONOCHROME2", Frames: [][]byte{frame, frame}}, []*dataset.Dataset{source()}, opts())
	if err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(tagClass); got != capture.MultiFrameSingleBitSC {
		t.Fatalf("SOP class %s", got)
	}
	got := pixels(roundTrip(t, ds))
	if len(got) != 4 { // 3 bytes, padded to an even length
		t.Fatalf("%d bytes of pixel data for 24 samples", len(got))
	}
	// Unpack and compare, which is what a reader does.
	for i, b := range append(append([]byte{}, frame...), frame...) {
		if bit := got[i/8] >> (i % 8) & 1; bit != b {
			t.Fatalf("sample %d is %d, want %d", i, bit, b)
		}
	}
}

// TestMultiFrameObjectsSayWhenTheFramesAre: a multi-frame object has Number of
// Frames, a Frame Increment Pointer and the attribute it names, and refuses
// to be written without Burned In Annotation.
func TestMultiFrameObjectsSayWhenTheFramesAre(t *testing.T) {
	images := []image.Image{gray8(3, 2, 0), gray8(3, 2, 1), gray8(3, 2, 2)}
	src := []*dataset.Dataset{source()}

	o := opts()
	ds, err := capture.FromImages(images, src, o)
	if err != nil {
		t.Fatal(err)
	}
	info, err := capture.Read(roundTrip(t, ds))
	if err != nil {
		t.Fatal(err)
	}
	if info.Frames != 3 || len(info.FrameIncrementPointer) != 1 || info.FrameIncrementPointer[0] != tag.New(0x0018, 0x2001) ||
		len(info.Vector) != 3 || info.Vector[2] != 3 || len(info.Issues) != 0 || info.BurnedInAnnotation != "NO" {
		t.Errorf("page numbers: %+v", info)
	}

	o.FrameTime = 40
	ds, _ = capture.FromImages(images, src, o)
	info, _ = capture.Read(roundTrip(t, ds))
	if info.FrameTime != 40 || info.FrameIncrementPointer[0] != tag.New(0x0018, 0x1063) || info.Vector != nil || len(info.Issues) != 0 {
		t.Errorf("frame time: %+v", info)
	}

	o = opts()
	o.FrameTimes = []float64{0, 40, 85.5}
	ds, _ = capture.FromImages(images, src, o)
	info, _ = capture.Read(roundTrip(t, ds))
	if info.FrameIncrementPointer[0] != tag.New(0x0018, 0x1065) || len(info.Vector) != 3 || info.Vector[2] != 85.5 || len(info.Issues) != 0 {
		t.Errorf("frame time vector: %+v", info)
	}

	for name, c := range map[string]struct {
		mutate func(*capture.Options)
		want   string
	}{
		"no burned in":      {func(o *capture.Options) { o.BurnedInAnnotation = "" }, "BurnedInAnnotation is required"},
		"a maybe":           {func(o *capture.Options) { o.BurnedInAnnotation = "MAYBE" }, "YES or NO"},
		"both times":        {func(o *capture.Options) { o.FrameTime = 1; o.FrameTimes = []float64{0, 1, 2} }, "both given"},
		"wrong count":       {func(o *capture.Options) { o.FrameTimes = []float64{0, 1} }, "2 FrameTimes for 3 frames"},
		"backwards":         {func(o *capture.Options) { o.FrameTimes = []float64{0, 5, 1} }, "before the frame before it"},
		"a conversion type": {func(o *capture.Options) { o.ConversionType = "XX" }, "ConversionType"},
	} {
		o := opts()
		c.mutate(&o)
		if _, err := capture.FromImages(images, src, o); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// TestFramesOfOneKindOnly: the frames of an object are of one size and kind.
func TestFramesOfOneKindOnly(t *testing.T) {
	src := []*dataset.Dataset{source()}
	if _, err := capture.FromImages([]image.Image{gray8(3, 2, 0), gray8(4, 2, 0)}, src, opts()); err == nil ||
		!strings.Contains(err.Error(), "image 2 is 4x2") {
		t.Errorf("sizes: %v", err)
	}
	if _, err := capture.FromImages([]image.Image{gray8(3, 2, 0), rgb8(3, 2, 0)}, src, opts()); err == nil {
		t.Error("gray and color")
	}
	clear := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if _, err := capture.FromImages([]image.Image{clear}, src, opts()); err == nil || !strings.Contains(err.Error(), "transparent") {
		t.Errorf("transparent: %v", err)
	}
	if _, err := capture.FromSamples(capture.Samples{Rows: 2, Columns: 2, SamplesPerPixel: 1, BitsAllocated: 8,
		Photometric: "MONOCHROME2", Frames: [][]byte{{1, 2, 3}}}, src, opts()); err == nil || !strings.Contains(err.Error(), "frame 1 holds 3 bytes") {
		t.Errorf("short frame: %v", err)
	}
}

// TestPixelsAreWhatWasGiven: the samples of a written object are the samples
// of the images, gray and color, 8 and 16 bits.
func TestPixelsAreWhatWasGiven(t *testing.T) {
	g := gray8(3, 2, 0)
	ds, err := capture.FromImages([]image.Image{g}, nil, opts())
	if err != nil {
		t.Fatal(err)
	}
	if got := pixels(roundTrip(t, ds)); !bytes.Equal(got, g.Pix) {
		t.Errorf("gray: % x, want % x", got, g.Pix)
	}
	c := rgb8(3, 2, 0)
	ds, _ = capture.FromImages([]image.Image{c}, nil, opts())
	var want []byte
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			p := c.RGBAAt(x, y)
			want = append(want, p.R, p.G, p.B)
		}
	}
	if got := pixels(roundTrip(t, ds)); !bytes.Equal(got, want) {
		t.Errorf("color: % x, want % x", got, want)
	}
	w := image.NewGray16(image.Rect(0, 0, 2, 1))
	w.SetGray16(0, 0, color.Gray16{Y: 0x1234})
	w.SetGray16(1, 0, color.Gray16{Y: 0xFEDC})
	ds, _ = capture.FromImages([]image.Image{w}, nil, opts())
	if got := pixels(roundTrip(t, ds)); !bytes.Equal(got, []byte{0x34, 0x12, 0xDC, 0xFE}) {
		t.Errorf("word: % x", got)
	}
}

// TestFromNothingMakesAWholeInstance: with no source the identity is new,
// and the Patient and Study the caller gives are kept.
func TestFromNothingMakesAWholeInstance(t *testing.T) {
	o := opts()
	o.Patient = dataset.NewDataset()
	_ = o.Patient.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte("ID7 ")))
	ds, err := capture.FromImages([]image.Image{gray8(2, 2, 0)}, nil, o)
	if err != nil {
		t.Fatal(err)
	}
	if ds.TextOrEmpty(tag.New(0x0010, 0x0020)) != "ID7" {
		t.Errorf("patient ID %q", ds.TextOrEmpty(tag.New(0x0010, 0x0020)))
	}
	for _, t2 := range []tag.Tag{tag.New(0x0020, 0x000D), tag.New(0x0020, 0x000E), tag.New(0x0008, 0x0018)} {
		if ds.TextOrEmpty(t2) == "" {
			t.Errorf("%v is not made", t2)
		}
	}
	if got := ds.TextOrEmpty(tag.New(0x0008, 0x0064)); got != "WSD" {
		t.Errorf("Conversion Type %q", got)
	}
}

// TestJPEGGoesInAsItIs: the fragment is the file, the transfer syntax JPEG
// Baseline, the color read from the header, and the object says it is lossy.
func TestJPEGGoesInAsItIs(t *testing.T) {
	var gray, color3 bytes.Buffer
	if err := jpeg.Encode(&gray, gray8(16, 8, 3), nil); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&color3, rgb8(16, 8, 3), nil); err != nil {
		t.Fatal(err)
	}
	ds, err := capture.FromJPEG([][]byte{color3.Bytes()}, []*dataset.Dataset{source()}, opts())
	if err != nil {
		t.Fatal(err)
	}
	back := roundTrip(t, ds)
	if back.TransferSyntaxUID() != compress.JPEGBaseline {
		t.Errorf("syntax %s", back.TransferSyntaxUID())
	}
	if got := back.TextOrEmpty(tag.New(0x0028, 0x0004)); got != "YBR_FULL_422" && got != "YBR_FULL" {
		t.Errorf("Photometric Interpretation %q", got)
	}
	if back.TextOrEmpty(tag.New(0x0028, 0x2110)) != "01" || back.TextOrEmpty(tag.New(0x0028, 0x2114)) != "ISO_10918_1" {
		t.Error("the object does not say it is lossy")
	}
	if !bytes.Contains(pixels(back), color3.Bytes()) {
		t.Error("the fragment is not the file")
	}

	// Two files, one frame each.
	two, err := capture.FromJPEG([][]byte{gray.Bytes(), gray.Bytes()}, []*dataset.Dataset{source()}, opts())
	if err != nil {
		t.Fatal(err)
	}
	if two.TextOrEmpty(tagClass) != capture.MultiFrameGrayscaleByteSC {
		t.Errorf("SOP class %s", two.TextOrEmpty(tagClass))
	}
	if _, err := capture.FromJPEG([][]byte{gray.Bytes(), color3.Bytes()}, nil, opts()); err == nil || !strings.Contains(err.Error(), "JPEG 2 is") {
		t.Errorf("a gray and a color JPEG: %v", err)
	}
	for name, data := range map[string][]byte{
		"not a jpeg":  []byte("hello"),
		"progressive": progressive(gray.Bytes()),
		"no scan":     gray.Bytes()[:20],
	} {
		if _, err := capture.FromJPEG([][]byte{data}, nil, opts()); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// progressive changes the frame marker of a baseline JPEG to SOF2, which is
// enough for the header check.
func progressive(data []byte) []byte {
	out := bytes.Clone(data)
	for i := 0; i+1 < len(out); i++ {
		if out[i] == 0xFF && out[i+1] == 0xC0 {
			out[i+1] = 0xC2
			break
		}
	}
	return out
}

// TestReadRefusesOtherClasses.
func TestReadRefusesOtherClasses(t *testing.T) {
	if _, err := capture.Read(source()); err == nil || !strings.Contains(err.Error(), "not a Secondary Capture") {
		t.Errorf("a CT: %v", err)
	}
}

// TestReadReportsWhatIsWrong: a multi-frame object with no pointer and a
// vector of the wrong length is read, and the problems are said.
func TestReadReportsWhatIsWrong(t *testing.T) {
	ds := dataset.NewDataset()
	set := func(tg tag.Tag, vr dataelem.VR, v string) { _ = ds.Add(dataelem.NewDataElement(tg, vr, []byte(v))) }
	set(tagClass, dataelem.UI, capture.MultiFrameGrayscaleByteSC+"\x00")
	set(tagFrames, dataelem.IS, "4 ")
	info, err := capture.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(info.Issues, "\n")
	for _, want := range []string{"Frame Increment Pointer is absent", "Burned In Annotation is absent"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no issue %q in\n%s", want, joined)
		}
	}
}

// TestLateralityIsWrittenOnlyWhereGeneralSeriesRequiresIt: Laterality is
// Type 2C, required for a paired body part with no Image Laterality and not
// to be included otherwise (PS3.5 7.4).
func TestLateralityIsWrittenOnlyWhereGeneralSeriesRequiresIt(t *testing.T) {
	lat := tag.New(0x0020, 0x0060)
	has := func(ds *dataset.Dataset) bool { _, ok := ds.Get(lat); return ok }
	img := []image.Image{gray8(2, 2, 0)}
	make1 := func(part, side string) (*dataset.Dataset, error) {
		o := opts()
		o.BodyPartExamined, o.Laterality = part, side
		return capture.FromImages(img, []*dataset.Dataset{source()}, o)
	}

	if ds, err := make1("", ""); err != nil || has(ds) {
		t.Errorf("no body part: err %v; want Laterality absent", err)
	}
	if ds, err := make1("HEAD", ""); err != nil || has(ds) {
		t.Errorf("HEAD is not paired: err %v; want Laterality absent", err)
	}
	ds, err := make1("KNEE", "")
	if err != nil || !has(ds) || ds.TextOrEmpty(lat) != "" {
		t.Errorf("KNEE with no side: err %v, want Laterality present and empty", err)
	}
	if ds, err = make1("KNEE", "L"); err != nil || ds.TextOrEmpty(lat) != "L" {
		t.Errorf("KNEE, L: err %v", err)
	}
	if _, err = make1("HEAD", "L"); err == nil {
		t.Error("a side for an unpaired body part was accepted")
	}
	if _, err = make1("KNEE", "X"); err == nil {
		t.Error("Laterality X was accepted")
	}
}
