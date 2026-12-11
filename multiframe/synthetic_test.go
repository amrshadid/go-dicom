package multiframe_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// image describes one Classic image of a synthetic series.
type image struct {
	class, modality string
	photometric     string
	z               float64
	number          int
	stored          int // Bits Stored
	signed          bool
	slope           string // Rescale Slope; empty for none
	window          string // "center\\width"; empty for none
	series          string
	samples         []uint16
	allocated       int      // Bits Allocated; 16 when 0
	padding         []uint16 // Pixel Padding Value and, if given, Pixel Padding Range Limit, as stored
}

// synth builds a Classic 3 by 2 image of a series from the attributes the
// Classic CT, MR and PET IODs require of one, with its samples.
func synth(t testing.TB, im image) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	set := func(g, e uint16, vr dataelem.VR, v any) {
		if err := ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	ui := func(g, e uint16, v string) {
		b := []byte(v)
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
		set(g, e, dataelem.UI, b)
	}
	us := func(g, e uint16, v uint16) { set(g, e, dataelem.US, []byte{byte(v), byte(v >> 8)}) }
	if im.series == "" {
		im.series = "1.2.826.0.1.3680043.10.511.3.1"
	}
	ui(0x0008, 0x0016, im.class)
	ui(0x0008, 0x0018, fmt.Sprintf("1.2.826.0.1.3680043.10.511.4.%d", im.number))
	ui(0x0020, 0x000D, "1.2.826.0.1.3680043.10.511.2")
	ui(0x0020, 0x000E, im.series)
	ui(0x0020, 0x0052, "1.2.826.0.1.3680043.10.511.5")
	set(0x0008, 0x0060, dataelem.CS, im.modality)
	set(0x0008, 0x0008, dataelem.CS, `ORIGINAL\PRIMARY\AXIAL`)
	set(0x0010, 0x0010, dataelem.PN, "Test^Patient")
	set(0x0010, 0x0020, dataelem.LO, "P1")
	set(0x0010, 0x0030, dataelem.DA, "")
	set(0x0010, 0x0040, dataelem.CS, "")
	set(0x0008, 0x0030, dataelem.TM, "")
	set(0x0008, 0x0090, dataelem.PN, "")
	set(0x0020, 0x0010, dataelem.SH, "1")
	set(0x0008, 0x0050, dataelem.SH, "")
	set(0x0020, 0x0011, dataelem.IS, "1")
	set(0x0020, 0x1040, dataelem.LO, "")
	set(0x0008, 0x0070, dataelem.LO, "Test")
	set(0x0008, 0x0020, dataelem.DA, "20240102")
	set(0x0008, 0x0023, dataelem.DA, "20240102")
	set(0x0008, 0x0033, dataelem.TM, fmt.Sprintf("1200%02d", im.number))
	set(0x0020, 0x0013, dataelem.IS, fmt.Sprint(im.number))
	set(0x0020, 0x0032, dataelem.DS, fmt.Sprintf(`0\0\%g`, im.z))
	set(0x0020, 0x0037, dataelem.DS, `1\0\0\0\1\0`)
	set(0x0028, 0x0030, dataelem.DS, `0.5\0.5`)
	set(0x0018, 0x0050, dataelem.DS, "2.5")
	set(0x0020, 0x1041, dataelem.DS, fmt.Sprintf("%g", im.z))
	set(0x0018, 0x1160, dataelem.SH, "BODY FILTER")
	us(0x0028, 0x0002, 1)
	set(0x0028, 0x0004, dataelem.CS, im.photometric)
	us(0x0028, 0x0010, 2)
	us(0x0028, 0x0011, 3)
	if im.allocated == 0 {
		im.allocated = 16
	}
	us(0x0028, 0x0100, uint16(im.allocated))
	us(0x0028, 0x0101, uint16(im.stored))
	us(0x0028, 0x0102, uint16(im.stored-1))
	rep := uint16(0)
	if im.signed {
		rep = 1
	}
	us(0x0028, 0x0103, rep)
	if im.slope != "" {
		set(0x0028, 0x1052, dataelem.DS, "0")
		set(0x0028, 0x1053, dataelem.DS, im.slope)
	}
	if im.window != "" {
		parts := strings.Split(im.window, `\`)
		set(0x0028, 0x1050, dataelem.DS, parts[0])
		set(0x0028, 0x1051, dataelem.DS, parts[1])
	}
	if len(im.padding) > 0 {
		vr := dataelem.US
		if im.signed {
			vr = dataelem.SS
		}
		set(0x0028, 0x0120, vr, []byte{byte(im.padding[0]), byte(im.padding[0] >> 8)})
		if len(im.padding) > 1 {
			set(0x0028, 0x0121, vr, []byte{byte(im.padding[1]), byte(im.padding[1] >> 8)})
		}
	}
	var px []byte
	for _, v := range im.samples {
		px = append(px, byte(v), byte(v>>8))
		if im.allocated == 32 {
			px = append(px, 0, 0)
		}
	}
	set(0x7FE0, 0x0010, dataelem.OW, px)
	ds.SetTransferSyntaxUID(uid.ExplicitVRLittleEndian().String())
	return ds
}

func ctImage(t testing.TB, n int, z float64) *dataset.Dataset {
	return synth(t, image{class: multiframe.CT.ClassicSOPClass(), modality: "CT", photometric: "MONOCHROME2", z: z, number: n,
		stored: 12, slope: "1", window: `40\400`, samples: []uint16{1, 2, 3, 4, 5, uint16(n)}})
}

// BenchmarkToEnhanced90 converts a series of 90 CT images into one Legacy
// Converted Enhanced CT instance: the size of series on which GetVRInfo,
// building its table on every call, was found to cost the conversion most
// of what it allocated.
func BenchmarkToEnhanced90(b *testing.B) {
	frames := make([]*dataset.Dataset, 90)
	for i := range frames {
		frames[i] = ctImage(b, i+1, float64(i)*2.5)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := multiframe.ToEnhanced(frames, multiframe.Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

// TestMonochrome1IsInvertedLosslessly proves that MONOCHROME1 images become the
// MONOCHROME2 the Legacy Converted Enhanced IODs require (PS3.3 A.70.3.1): every
// stored value v is 2^BitsStored - 1 - v, and the window center moves with it, so
// that what a viewer shows is what it showed.
func TestMonochrome1IsInvertedLosslessly(t *testing.T) {
	var frames []*dataset.Dataset
	for i := 1; i <= 2; i++ {
		frames = append(frames, synth(t, image{class: multiframe.MR.ClassicSOPClass(), modality: "MR", photometric: "MONOCHROME1",
			z: float64(i), number: i, stored: 12, window: `1000\500`, samples: []uint16{0, 1, 100, 4094, 4095, uint16(i)}}))
	}
	enh, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if get(enh, 0x0028, 0x0004) != "MONOCHROME2" {
		t.Errorf("Photometric Interpretation %q", get(enh, 0x0028, 0x0004))
	}
	px := pixels(t, enh)
	for i, want := range []uint16{4095, 4094, 3995, 1, 0, 4095 - 1, 4095, 4094, 3995, 1, 0, 4095 - 2} {
		if got := uint16(px[2*i]) | uint16(px[2*i+1])<<8; got != want {
			t.Errorf("sample %d is %d, want %d", i, got, want)
		}
	}
	voi := items(t, items(t, enh, 0x5200, 0x9229)[0], 0x0028, 0x9132)
	// 4095 - 1000, plus 1 because the linear window is not symmetric about its center.
	if len(voi) != 1 || get(voi[0], 0x0028, 0x1050) != "3096" {
		t.Errorf("Frame VOI LUT %v", voi)
	}
	// An image whose values a Rescale Slope changes cannot be inverted without
	// changing them, and is refused.
	bad := synth(t, image{class: multiframe.MR.ClassicSOPClass(), modality: "MR", photometric: "MONOCHROME1", z: 1, number: 1, stored: 12,
		slope: "2", samples: []uint16{1, 2, 3, 4, 5, 6}})
	if _, err := multiframe.ToEnhanced([]*dataset.Dataset{bad}, multiframe.Options{}); err == nil || !strings.Contains(err.Error(), "MONOCHROME1") {
		t.Errorf("a MONOCHROME1 image with a Rescale Slope of 2: %v", err)
	}
}

// TestPETSeries proves the conversion of a PET series: the Legacy Converted
// Enhanced PET Image class, its own Frame Type Macro, and a Pixel Value
// Transformation Macro (Type 1 of the IOD) from the images' Rescale Slope.
func TestPETSeries(t *testing.T) {
	var frames []*dataset.Dataset
	for i := 1; i <= 3; i++ {
		frames = append(frames, synth(t, image{class: multiframe.PET.ClassicSOPClass(), modality: "PT", photometric: "MONOCHROME2",
			z: float64(i * 3), number: i, stored: 16, slope: "0.5", samples: []uint16{1, 2, 3, 4, 5, uint16(i)}}))
	}
	enh, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	checkValid(t, enh)
	if get(enh, 0x0008, 0x0016) != "1.2.840.10008.5.1.4.1.1.128.1" {
		t.Errorf("SOP Class UID %q", get(enh, 0x0008, 0x0016))
	}
	shared := items(t, enh, 0x5200, 0x9229)[0]
	if ft := items(t, shared, 0x0018, 0x9751); len(ft) != 1 || get(ft[0], 0x0008, 0x9007) != `ORIGINAL\PRIMARY\AXIAL\NONE` {
		t.Errorf("PET Frame Type: %v", ft)
	}
	pvt := items(t, shared, 0x0028, 0x9145)
	if len(pvt) != 1 || get(pvt[0], 0x0028, 0x1053) != "0.5" || get(pvt[0], 0x0028, 0x1054) != "US" {
		t.Errorf("Pixel Value Transformation: %v", pvt)
	}
	// With no window in the images, the PET IOD's Frame VOI LUT is the whole range.
	voi := items(t, shared, 0x0028, 0x9132)
	if len(voi) != 1 || get(voi[0], 0x0028, 0x1051) != "65536" || get(voi[0], 0x0028, 0x1050) != "32768" {
		t.Errorf("Frame VOI LUT: %v", voi)
	}
}

// TestToEnhancedRefusesWhatItCannotConvert proves each condition under which
// the images are not one convertible series, with the reason in the error.
func TestToEnhancedRefusesWhatItCannotConvert(t *testing.T) {
	a, b := ctImage(t, 1, 0), ctImage(t, 2, 2.5)
	other := ctImage(t, 3, 5)
	if err := other.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000D), dataelem.UI, []byte("1.2.3.4\x00"))); err != nil {
		t.Fatal(err)
	}
	noFrame := ctImage(t, 4, 7.5)
	noFrame.Remove(tag.New(0x0020, 0x0052))
	multi := ctImage(t, 5, 10)
	if err := multi.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "2")); err != nil {
		t.Fatal(err)
	}
	us := synth(t, image{class: multiframe.CT.ClassicSOPClass(), modality: "CT", photometric: "MONOCHROME2", z: 1, number: 6, stored: 12, samples: []uint16{1, 2, 3, 4, 5, 6}})
	sc := dataset.NewDataset()
	_ = sc.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.7\x00")))
	for _, c := range []struct {
		name   string
		frames []*dataset.Dataset
		want   string
	}{
		{"none", nil, "no images"},
		{"another study", []*dataset.Dataset{a, other}, "Study Instance UID"},
		{"no frame of reference", []*dataset.Dataset{noFrame}, "Frame of Reference"},
		{"a multi-frame image", []*dataset.Dataset{multi}, "single-frame"},
		{"another class", []*dataset.Dataset{sc}, "not a Classic CT, MR or PET"},
		{"valid", []*dataset.Dataset{a, b, us}, ""},
	} {
		_, err := multiframe.ToEnhanced(c.frames, multiframe.Options{})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want one naming %q", c.name, err, c.want)
		}
	}
}

// TestConversionIsRepeatable proves that converting the same images gives the
// same instance, UIDs included, as PS3.4 C.3.5 requires of an archive; that
// other images give other UIDs; and that Options names them when it is asked to.
func TestConversionIsRepeatable(t *testing.T) {
	frames := []*dataset.Dataset{ctImage(t, 1, 0), ctImage(t, 2, 2.5)}
	one, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	two, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if d := dataset.Diff(one, two, dataset.DiffOptions{}); len(d) != 0 {
		t.Errorf("a second conversion differs: %v", d)
	}
	three, _ := multiframe.ToEnhanced(frames[:1], multiframe.Options{})
	if get(three, 0x0008, 0x0018) == get(one, 0x0008, 0x0018) {
		t.Errorf("a conversion of other images has the same SOP Instance UID")
	}
	named, _ := multiframe.ToEnhanced(frames, multiframe.Options{SOPInstanceUID: "1.2.3", SeriesInstanceUID: "1.2.4"})
	if get(named, 0x0008, 0x0018) != "1.2.3" || get(named, 0x0020, 0x000E) != "1.2.4" {
		t.Errorf("UIDs %q %q", get(named, 0x0008, 0x0018), get(named, 0x0020, 0x000E))
	}
}

// TestFrameVaryingAttributesAreNotShared proves that a Pixel Spacing or a
// window that differs between images is in the item of each frame, and one that
// does not is in the shared item, so that a viewer reading a frame's own item
// and the shared one gets each frame's value.
func TestFrameVaryingAttributesAreNotShared(t *testing.T) {
	a, b := ctImage(t, 1, 0), ctImage(t, 2, 2.5)
	if err := b.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1050), dataelem.DS, "80")); err != nil {
		t.Fatal(err)
	}
	enh, err := multiframe.ToEnhanced([]*dataset.Dataset{a, b}, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	shared := items(t, enh, 0x5200, 0x9229)[0]
	if len(items(t, shared, 0x0028, 0x9132)) != 0 || len(items(t, shared, 0x0028, 0x9110)) != 1 {
		t.Errorf("the window differs and is shared, or the pixel spacing does not and is not")
	}
	for i, want := range []string{"40", "80"} {
		per := items(t, enh, 0x5200, 0x9230)[i]
		voi := items(t, per, 0x0028, 0x9132)
		if len(voi) != 1 || get(voi[0], 0x0028, 0x1050) != want {
			t.Errorf("frame %d Frame VOI LUT %v, want %s", i+1, voi, want)
		}
	}
}

// TestViewConvertsEachSeries proves ApplyView: the ENHANCED view of a set holds
// one enhanced image for each series of Classic CT and MR images, in the place of
// the first of them, and leaves everything else as it is; the CLASSIC view of
// that gives a Classic image for each frame; and the default view is the set.
func TestViewConvertsEachSeries(t *testing.T) {
	var set []*dataset.Dataset
	for i := 0; i < 3; i++ {
		set = append(set, ctImage(t, i+1, float64(i)*2.5))
	}
	mr := synth(t, image{class: multiframe.MR.ClassicSOPClass(), modality: "MR", photometric: "MONOCHROME2", z: 0, number: 1, stored: 12,
		series: "1.2.826.0.1.3680043.10.511.3.2", samples: []uint16{1, 2, 3, 4, 5, 6}})
	sc := dataset.NewDataset()
	_ = sc.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.7\x00")))
	_ = sc.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.3.9\x00")))
	set = append(set, sc, mr)

	def, err := multiframe.ApplyView(set, multiframe.DefaultView, multiframe.Options{})
	if err != nil || len(def.Instances) != 5 || len(def.Conversions) != 0 {
		t.Fatalf("default view: %v %+v", err, def)
	}
	enh, err := multiframe.ApplyView(set, multiframe.EnhancedView, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(enh.Instances) != 3 || len(enh.Conversions) != 2 || len(enh.Unconverted) != 0 {
		t.Fatalf("enhanced view: %d instances, %d conversions, %v unconverted", len(enh.Instances), len(enh.Conversions), enh.Unconverted)
	}
	classes := []string{get(enh.Instances[0], 0x0008, 0x0016), get(enh.Instances[1], 0x0008, 0x0016), get(enh.Instances[2], 0x0008, 0x0016)}
	if classes[0] != multiframe.CT.LegacyConvertedSOPClass() || classes[1] != "1.2.840.10008.5.1.4.1.1.7" || classes[2] != multiframe.MR.LegacyConvertedSOPClass() {
		t.Errorf("classes %v", classes)
	}
	if got := enh.Conversions[0]; len(got.Sources) != 3 || len(got.Results) != 1 || got.Results[0] != get(enh.Instances[0], 0x0008, 0x0018) {
		t.Errorf("conversion %+v", got)
	}
	// C.3.5: a converted instance names its converter in Contributing Equipment Sequence.
	if ce := items(t, enh.Instances[0], 0x0018, 0xA001); len(ce) != 1 || get(ce[0], 0x0008, 0x0070) != "go-dicom" {
		t.Errorf("Contributing Equipment Sequence %v", ce)
	}
	again, _ := multiframe.ApplyView(set, multiframe.EnhancedView, multiframe.Options{})
	if get(again.Instances[0], 0x0008, 0x0018) != classes0UID(enh) {
		t.Errorf("the view is not repeatable")
	}

	classic, err := multiframe.ApplyView(enh.Instances, multiframe.ClassicView, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(classic.Instances) != 5 {
		t.Fatalf("classic view has %d instances", len(classic.Instances))
	}
	for i, ds := range classic.Instances[:3] {
		if get(ds, 0x0008, 0x0016) != multiframe.CT.ClassicSOPClass() || get(ds, 0x0020, 0x0032) != get(set[i], 0x0020, 0x0032) ||
			!bytes.Equal(pixels(t, ds), pixels(t, set[i])) {
			t.Errorf("classic image %d differs from the original", i+1)
		}
	}
	if _, err := multiframe.ParseView("RIGHT"); err == nil {
		t.Errorf("ParseView accepted RIGHT")
	}
	if v, err := multiframe.ParseView("ENHANCED"); err != nil || v != multiframe.EnhancedView || v.String() != "ENHANCED" {
		t.Errorf("ParseView(ENHANCED) = %v %v", v, err)
	}
}

func classes0UID(r *multiframe.ViewResult) string { return get(r.Instances[0], 0x0008, 0x0018) }

// TestTrueEnhancedDropsWhatClassicLacks proves that an instance of the true
// Enhanced CT class converts to Classic images that keep what a Classic CT image
// holds and report what it does not: its CT Exposure Time in ms has no Classic
// attribute under that tag, so it is named in Dropped and is not in the images.
func TestTrueEnhancedDropsWhatClassicLacks(t *testing.T) {
	enh, err := multiframe.ToEnhanced([]*dataset.Dataset{ctImage(t, 1, 0), ctImage(t, 2, 2.5)}, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := enh.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte(multiframe.CT.EnhancedSOPClass()+"\x00"))); err != nil {
		t.Fatal(err)
	}
	exposure := dataset.NewDataset()
	_ = exposure.Add(dataelem.NewDataElement(tag.New(0x0018, 0x9328), dataelem.FD, []byte{0, 0, 0, 0, 0, 0, 0x59, 0x40}))
	sq := sequence.New()
	_ = sq.Append(exposure)
	shared := items(t, enh, 0x5200, 0x9229)[0]
	_ = shared.Add(dataelem.NewDataElement(tag.New(0x0018, 0x9321), dataelem.SQ, sq))
	got, err := multiframe.ToClassic(enh, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Instances) != 2 {
		t.Fatalf("%d images", len(got.Instances))
	}
	found := map[string]bool{}
	for _, d := range got.Dropped {
		found[d.String()] = true
	}
	if !found["(0018,9328)"] {
		t.Errorf("Dropped %v does not name Exposure Time in ms (0018,9328)", got.Dropped)
	}
	for i, ds := range got.Instances {
		if ds.Contains(tag.New(0x0018, 0x9328)) || get(ds, 0x0020, 0x0032) == "" || get(ds, 0x0028, 0x1053) != "1" {
			t.Errorf("image %d: exposure kept, or position or rescale lost", i+1)
		}
	}
}
