package anonymize_test

import (
	"errors"
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The Clean Graphics Option (PS3.15 E.3.3): the text of a graphic annotation
// and of an overlay is cleaned, geometry is kept, and an overlay is kept only
// when someone looked at it.

var (
	tagGraphicAnnotations = tag.New(0x0070, 0x0001)
	tagTextObjects        = tag.New(0x0070, 0x0008)
	tagGraphicObjects     = tag.New(0x0070, 0x0009)
	tagUnformattedText    = tag.New(0x0070, 0x0006)
	tagGraphicData        = tag.New(0x0070, 0x0022)
)

func sequenceOf(t *testing.T, items ...*dataset.Dataset) *sequence.Sequence {
	t.Helper()
	seq := sequence.New()
	for _, item := range items {
		if err := seq.Append(item); err != nil {
			t.Fatal(err)
		}
	}
	return seq
}

func itemAt(t *testing.T, seq *sequence.Sequence, i int) *dataset.Dataset {
	t.Helper()
	item, err := seq.Get(i)
	if err != nil {
		t.Fatal(err)
	}
	return item.(*dataset.Dataset)
}

func sequenceIn(t *testing.T, ds *dataset.Dataset, tg tag.Tag) *sequence.Sequence {
	t.Helper()
	elem, ok := ds.Get(tg)
	if !ok {
		t.Fatalf("%s is not in the data set", tg)
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		t.Fatalf("%s is not a sequence", tg)
	}
	return seq
}

// presentationState is a GSPS with a patient, and a graphic annotation with a
// text object that names the patient, and a polyline.
func presentationState(t *testing.T, text string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "SMITH^JOHN")
	withValue(t, ds, tag.New(0x0010, 0x0020), dataelem.LO, "MRN12345")

	textItem := dataset.NewDataset()
	withValue(t, textItem, tagUnformattedText, dataelem.ST, text)
	line := dataset.NewDataset()
	withValue(t, line, tag.New(0x0070, 0x0023), dataelem.CS, "POLYLINE")
	withValue(t, line, tagGraphicData, dataelem.FL, "\x00\x00\x80\x3f\x00\x00\x00\x40\x00\x00\x40\x40\x00\x00\x80\x40")
	annotation := dataset.NewDataset()
	withValue(t, annotation, tag.New(0x0070, 0x0002), dataelem.CS, "LAYER1")
	for tg, seq := range map[tag.Tag]*sequence.Sequence{
		tagTextObjects: sequenceOf(t, textItem), tagGraphicObjects: sequenceOf(t, line),
	} {
		if err := annotation.Add(dataelem.NewDataElement(tg, dataelem.SQ, seq)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.Add(dataelem.NewDataElement(tagGraphicAnnotations, dataelem.SQ, sequenceOf(t, annotation))); err != nil {
		t.Fatal(err)
	}
	return ds
}

// annotationParts returns the text of the text object and the bytes of the
// polyline's Graphic Data in the first graphic annotation.
func annotationParts(t *testing.T, ds *dataset.Dataset) (text, geometry string) {
	t.Helper()
	annotation := itemAt(t, sequenceIn(t, ds, tagGraphicAnnotations), 0)
	text, _ = valueOf(itemAt(t, sequenceIn(t, annotation, tagTextObjects), 0), tagUnformattedText)
	elem, ok := itemAt(t, sequenceIn(t, annotation, tagGraphicObjects), 0).Get(tagGraphicData)
	if !ok {
		t.Fatal("the polyline lost its Graphic Data")
	}
	raw, _ := elem.Bytes()
	return strings.TrimSpace(text), string(raw)
}

func TestCleanGraphicsReplacesTheTextOfAnAnnotation(t *testing.T) {
	ds := presentationState(t, "Lesion, SMITH JOHN, MRN12345")
	_, before := annotationParts(t, ds)
	a := mustNew(t, anonymize.Options{CleanGraphics: true})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	text, geometry := annotationParts(t, ds)
	if text != "CLEANED" {
		t.Errorf("text object = %q, want CLEANED", text)
	}
	if geometry != before {
		t.Errorf("geometry changed: %x, was %x", geometry, before)
	}
	if got := methodValues(t, ds); !slices.Contains(got, "113103") {
		t.Errorf("method codes %v lack Clean Graphics (113103)", got)
	}
}

func TestCleanGraphicsScrubsTheNameOutOfAnAnnotation(t *testing.T) {
	ds := presentationState(t, "Lesion, SMITH JOHN, MRN12345 right")
	_, before := annotationParts(t, ds)
	a := mustNewConfig(t, anonymize.Config{
		Options:     anonymize.Options{CleanGraphics: true},
		TextCleaner: anonymize.ScrubKnownIdentifiers,
	})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	text, geometry := annotationParts(t, ds)
	if text != "Lesion, * *, * right" {
		t.Errorf("text object = %q, want the identifiers replaced with *", text)
	}
	if geometry != before {
		t.Errorf("geometry changed")
	}
}

// Without the option the annotations take the Basic Profile's D, which
// applies to the sequence and all of its contents (PS3.15 Table E.1-1a):
// the annotation and its objects are kept, the text is the dummy, and the
// geometry is a zero for each number it held.
func TestBasicReplacesTheAnnotationsWithDummies(t *testing.T) {
	ds := presentationState(t, "SMITH JOHN")
	a := mustNew(t, anonymize.Options{})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if seq := sequenceIn(t, ds, tagGraphicAnnotations); seq.Length() != 1 {
		t.Fatalf("Basic kept %d annotations, want 1", seq.Length())
	}
	text, geometry := annotationParts(t, ds)
	if text != "ANONYMIZED" {
		t.Errorf("text object = %q, want the dummy", text)
	}
	if geometry != string(make([]byte, 16)) {
		t.Errorf("geometry = %x, want four zeros", geometry)
	}
	if holds(ds, "SMITH") {
		t.Error("the name survived in the annotation")
	}
}

// A custom action on the text decides, as everywhere.
func TestCleanGraphicsCustomActionOnAnnotationTextWins(t *testing.T) {
	ds := presentationState(t, "keep me")
	a := mustNew(t, anonymize.Options{CleanGraphics: true})
	a.SetCustomAction(tagUnformattedText, anonymize.ActionKeep)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if text, _ := annotationParts(t, ds); text != "keep me" {
		t.Errorf("text = %q, want the custom Keep", text)
	}
}

func methodValues(t *testing.T, ds *dataset.Dataset) []string {
	t.Helper()
	var out []string
	seq := sequenceIn(t, ds, tag.New(0x0012, 0x0064))
	for i := 0; i < seq.Length(); i++ {
		out = append(out, strings.TrimSpace(itemAt(t, seq, i).TextOrEmpty(tag.New(0x0008, 0x0100))))
	}
	return out
}

// overlayImage is an image with overlay group 6000, a 16 by 8 plane with
// every bit set, and a curve.
func overlayImage(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "SMITH^JOHN")
	withValue(t, ds, tag.New(0x0010, 0x0020), dataelem.LO, "MRN12345")
	add := func(g, e uint16, vr dataelem.VR, v []byte) {
		t.Helper()
		if err := ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	add(0x6000, 0x0010, dataelem.US, usBytes(8))
	add(0x6000, 0x0011, dataelem.US, usBytes(16))
	add(0x6000, 0x0022, dataelem.LO, []byte("Overlay of SMITH JOHN "))
	add(0x6000, 0x0040, dataelem.CS, []byte("G "))
	add(0x6000, 0x0050, dataelem.SS, usBytes(1, 1))
	add(0x6000, 0x0100, dataelem.US, usBytes(1))
	add(0x6000, 0x0102, dataelem.US, usBytes(0))
	add(0x6000, 0x1500, dataelem.LO, []byte("Label MRN12345 "))
	add(0x6000, 0x3000, dataelem.OW, slices.Repeat([]byte{0xFF}, 16))
	add(0x6000, 0x4000, dataelem.LT, []byte("Comment SMITH "))
	add(0x5000, 0x3000, dataelem.OW, []byte{1, 2})
	return ds
}

// planeBits returns the Overlay Data of group 6000 as a row-major list of
// bits of a 16 by 8 plane, the first in the least significant bit of the
// first byte.
func planeBits(t *testing.T, ds *dataset.Dataset) []bool {
	t.Helper()
	elem, ok := ds.Get(tag.New(0x6000, 0x3000))
	if !ok {
		t.Fatal("no Overlay Data")
	}
	raw, _ := elem.Bytes()
	var bits []bool
	for i := 0; i < 16*8; i++ {
		bits = append(bits, raw[i>>3]>>(uint(i)&7)&1 != 0)
	}
	return bits
}

func TestCleanGraphicsRemovesAnOverlayNobodyLookedAt(t *testing.T) {
	ds := overlayImage(t)
	a := mustNew(t, anonymize.Options{CleanGraphics: true})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if left := groupTags(ds, 0x5000, 0x601E); len(left) != 0 {
		t.Errorf("overlay and curve attributes left: %v", left)
	}
	if got := methodValues(t, ds); !slices.Contains(got, "113103") {
		t.Errorf("method codes %v lack Clean Graphics: the overlay was removed", got)
	}
}

func TestCleanGraphicsKeepsAnOverlayTheCallerCleaned(t *testing.T) {
	ds := overlayImage(t)
	a := mustNewConfig(t, anonymize.Config{
		Options:     anonymize.Options{CleanGraphics: true},
		TextCleaner: anonymize.ScrubKnownIdentifiers,
	})
	// Two rows of the plane, and a part of a sixth.
	if err := a.CleanOverlay(ds, 0x6000,
		dataset.PixelRegion{X: 0, Y: 0, Width: 16, Height: 2},
		dataset.PixelRegion{X: 4, Y: 5, Width: 3, Height: 1}); err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	bits := planeBits(t, ds)
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			want := true
			if y < 2 || (y == 5 && x >= 4 && x < 7) {
				want = false
			}
			if bits[y*16+x] != want {
				t.Fatalf("bit (%d,%d) = %v, want %v", x, y, bits[y*16+x], want)
			}
		}
	}
	if v, ok := ds.Uint(tag.New(0x6000, 0x0010)); !ok || v != 8 {
		t.Errorf("Overlay Rows = %d, %v: the group should be kept", v, ok)
	}
	for _, c := range []struct {
		element uint16
		want    string
	}{{0x0022, "Overlay of * *"}, {0x1500, "Label *"}, {0x4000, "Comment *"}} {
		if got := strings.TrimSpace(ds.TextOrEmpty(tag.New(0x6000, c.element))); got != c.want {
			t.Errorf("(6000,%04X) = %q, want %q", c.element, got, c.want)
		}
	}
	if _, ok := ds.Get(tag.New(0x5000, 0x3000)); ok {
		t.Error("Curve Data was kept")
	}
	if got := methodValues(t, ds); !slices.Contains(got, "113103") {
		t.Errorf("method codes %v lack Clean Graphics", got)
	}
}

// With the default cleaner the text of a kept overlay is replaced.
func TestCleanGraphicsTextOfAKeptOverlayIsCleaned(t *testing.T) {
	ds := overlayImage(t)
	a := mustNew(t, anonymize.Options{CleanGraphics: true})
	if err := a.CleanOverlay(ds, 0x6000); err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	for _, e := range []uint16{0x0022, 0x1500, 0x4000} {
		if got := strings.TrimSpace(ds.TextOrEmpty(tag.New(0x6000, e))); got != "CLEANED" {
			t.Errorf("(6000,%04X) = %q, want CLEANED", e, got)
		}
	}
}

func TestCleanOverlayRefusesWhatItCannotClean(t *testing.T) {
	a := mustNew(t, anonymize.Options{CleanGraphics: true})
	ds := overlayImage(t)
	if err := a.CleanOverlay(ds, 0x6002); !errors.Is(err, anonymize.ErrNoOverlay) {
		t.Errorf("a group with no overlay: %v", err)
	}
	if err := a.CleanOverlay(ds, 0x6001); err == nil {
		t.Error("an odd group was accepted")
	}
	before := planeBits(t, ds)
	if err := a.CleanOverlay(ds, 0x6000, dataset.PixelRegion{X: 100, Y: 100, Width: 4, Height: 4}); err == nil {
		t.Error("a region outside the plane was accepted")
	}
	if !slices.Equal(planeBits(t, ds), before) {
		t.Error("the plane changed on an error")
	}
	if err := a.CleanOverlay(nil, 0x6000); err == nil {
		t.Error("a nil data set was accepted")
	}
}

// Without the option, cleaning an overlay changes nothing about what Basic
// does with it.
func TestBasicRemovesACleanedOverlay(t *testing.T) {
	ds := overlayImage(t)
	a := mustNew(t, anonymize.Options{})
	if err := a.CleanOverlay(ds, 0x6000); err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if left := groupTags(ds, 0x6000, 0x601E); len(left) != 0 {
		t.Errorf("Basic left %v", left)
	}
}

// rectDetector finds one rectangle in every picture it is shown.
type rectDetector image.Rectangle

func (r rectDetector) DetectText(image.Image) []image.Rectangle {
	return []image.Rectangle{image.Rectangle(r)}
}

func TestOverlayDetectorFillsWhatItFindsAndSaysSo(t *testing.T) {
	ds := overlayImage(t)
	a := mustNewConfig(t, anonymize.Config{
		Options:         anonymize.Options{CleanGraphics: true},
		OverlayDetector: rectDetector(image.Rect(0, 0, 16, 2)),
	})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	bits := planeBits(t, ds)
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			if want := y >= 2; bits[y*16+x] != want {
				t.Fatalf("bit (%d,%d) = %v, want %v", x, y, bits[y*16+x], want)
			}
		}
	}
	if got := strings.TrimSpace(ds.TextOrEmpty(tag.New(0x6000, 0x0022))); got != "CLEANED" {
		t.Errorf("Overlay Description = %q", got)
	}
	if !strings.Contains(ds.TextOrEmpty(tag.New(0x0012, 0x0063)), anonymize.AutomaticRedactionNote) {
		t.Errorf("De-identification Method does not say the redaction was automatic and unverified: %q",
			ds.TextOrEmpty(tag.New(0x0012, 0x0063)))
	}
	if got := methodValues(t, ds); slices.Contains(got, "113103") {
		t.Errorf("method codes %v claim Clean Graphics for an overlay only a detector looked at", got)
	}
}

// A person's regions beat the detector, and make the claim.
func TestOverlayDetectorDoesNotOverrideTheCaller(t *testing.T) {
	ds := overlayImage(t)
	a := mustNewConfig(t, anonymize.Config{
		Options:         anonymize.Options{CleanGraphics: true},
		OverlayDetector: rectDetector(image.Rect(0, 0, 16, 2)),
	})
	if err := a.CleanOverlay(ds, 0x6000, dataset.PixelRegion{X: 0, Y: 7, Width: 16, Height: 1}); err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	bits := planeBits(t, ds)
	if !bits[0] || bits[7*16] {
		t.Errorf("the detector ran on a cleaned overlay, or the caller's region was not filled")
	}
	if got := methodValues(t, ds); !slices.Contains(got, "113103") {
		t.Errorf("method codes %v lack Clean Graphics", got)
	}
}

// Regions over more of the plane than text covers are no text: the overlay
// is removed, as without a detector.
func TestOverlayDetectorImplausibleRegionsRemoveTheOverlay(t *testing.T) {
	ds := overlayImage(t)
	a := mustNewConfig(t, anonymize.Config{
		Options:         anonymize.Options{CleanGraphics: true},
		OverlayDetector: rectDetector(image.Rect(0, 0, 16, 8)),
	})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if left := groupTags(ds, 0x6000, 0x601E); len(left) != 0 {
		t.Errorf("overlay attributes left: %v", left)
	}
	if got := methodValues(t, ds); !slices.Contains(got, "113103") {
		t.Errorf("method codes %v lack Clean Graphics", got)
	}
}

// The built-in detector is given the plane as a picture. An all-set plane has
// no strokes: nothing is found and nothing changes, and the overlay is kept
// and said to be unverified.
func TestOverlayDetectorWithTheBuiltInDetector(t *testing.T) {
	ds := overlayImage(t)
	a := mustNewConfig(t, anonymize.Config{
		Options:         anonymize.Options{CleanGraphics: true},
		OverlayDetector: anonymize.NewTextDetector(),
	})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if _, ok := ds.Get(tag.New(0x6000, 0x3000)); !ok {
		t.Error("an overlay with nothing found was removed")
	}
	if got := methodValues(t, ds); slices.Contains(got, "113103") {
		t.Errorf("method codes %v claim Clean Graphics", got)
	}
}

// A multi-frame overlay is filled in every frame.
func TestCleanOverlayFillsEveryFrame(t *testing.T) {
	ds := overlayImage(t)
	withValue(t, ds, tag.New(0x6000, 0x0015), dataelem.IS, "2")
	if err := ds.SetValue(tag.New(0x6000, 0x3000), slices.Repeat([]byte{0xFF}, 32)); err != nil {
		t.Fatal(err)
	}
	a := mustNew(t, anonymize.Options{CleanGraphics: true})
	if err := a.CleanOverlay(ds, 0x6000, dataset.PixelRegion{X: 0, Y: 0, Width: 16, Height: 1}); err != nil {
		t.Fatal(err)
	}
	elem, _ := ds.Get(tag.New(0x6000, 0x3000))
	got, _ := elem.Bytes()
	for _, i := range []int{0, 1, 16, 17} {
		if got[i] != 0 {
			t.Errorf("byte %d = %#x, want the first row of each frame cleared", i, got[i])
		}
	}
	if got[2] != 0xFF || got[18] != 0xFF {
		t.Errorf("a row that is not in the region was changed")
	}
}

// TestOverlayDataPastThePlaneIsDropped: Overlay Data longer than its rows,
// columns and frames need holds bits no frame shows, and no region or
// detector looks at them. They were written back as they were, with the
// Clean Graphics code recorded for an overlay whose excess still held what
// it held (PS3.15 E.3.3). The Overlay Data is cut to the bytes the plane
// needs, padded to even length (PS3.5 8.1.2), whether the caller or the
// detector cleaned it.
func TestOverlayDataPastThePlaneIsDropped(t *testing.T) {
	long := func(t *testing.T) *dataset.Dataset {
		ds := overlayImage(t)
		if err := ds.SetValue(tag.New(0x6000, 0x3000), slices.Repeat([]byte{0xFF}, 16+6)); err != nil {
			t.Fatal(err)
		}
		return ds
	}
	data := func(t *testing.T, ds *dataset.Dataset) []byte {
		elem, ok := ds.Get(tag.New(0x6000, 0x3000))
		if !ok {
			t.Fatal("no Overlay Data")
		}
		raw, _ := elem.Bytes()
		return raw
	}

	t.Run("caller", func(t *testing.T) {
		ds := long(t)
		a := mustNew(t, anonymize.Options{CleanGraphics: true})
		if err := a.CleanOverlay(ds, 0x6000, dataset.PixelRegion{X: 0, Y: 0, Width: 16, Height: 8}); err != nil {
			t.Fatal(err)
		}
		if got := data(t, ds); !slices.Equal(got, make([]byte, 16)) {
			t.Errorf("Overlay Data % x, want 16 zero bytes", got)
		}
	})
	t.Run("detector", func(t *testing.T) {
		ds := long(t)
		a := mustNewConfig(t, anonymize.Config{
			Options:         anonymize.Options{CleanGraphics: true},
			OverlayDetector: rectDetector(image.Rect(0, 0, 16, 2)),
		})
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		want := append(make([]byte, 4), slices.Repeat([]byte{0xFF}, 12)...)
		if got := data(t, ds); !slices.Equal(got, want) {
			t.Errorf("Overlay Data % x, want % x", got, want)
		}
	})
	t.Run("odd plane", func(t *testing.T) {
		// 8 by 3 is 3 bytes, written as 4.
		ds := long(t)
		if err := ds.SetValue(tag.New(0x6000, 0x0010), usBytes(3)); err != nil {
			t.Fatal(err)
		}
		if err := ds.SetValue(tag.New(0x6000, 0x0011), usBytes(8)); err != nil {
			t.Fatal(err)
		}
		a := mustNew(t, anonymize.Options{CleanGraphics: true})
		if err := a.CleanOverlay(ds, 0x6000, dataset.PixelRegion{X: 0, Y: 0, Width: 8, Height: 3}); err != nil {
			t.Fatal(err)
		}
		if got := data(t, ds); !slices.Equal(got, make([]byte, 4)) {
			t.Errorf("Overlay Data % x, want 4 zero bytes", got)
		}
	})
}
