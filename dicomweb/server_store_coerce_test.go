package dicomweb

import (
	"bytes"
	"encoding/binary"
	raster "image"
	"image/color"
	"image/png"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// originalAttributes is the one item of the Original Attributes Sequence
// of ds, and its Modified Attributes item, failing unless there is exactly
// one, given for the reason.
func originalAttributes(t *testing.T, ds *dataset.Dataset, reason string) *dataset.Dataset {
	t.Helper()
	seq, err := ds.GetSequence(tagOriginalAttributesSequence)
	if err != nil {
		t.Fatalf("no Original Attributes Sequence: %v", err)
	}
	if seq.Length() != 1 {
		t.Fatalf("%d items in the Original Attributes Sequence", seq.Length())
	}
	item, err := ds.GetSequenceDataset(tagOriginalAttributesSequence, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(item, tagReasonForModification); got != reason {
		t.Errorf("Reason for the Attribute Modification %q, want %q", got, reason)
	}
	if got := text(item, tagModifyingSystem); got != uid.ImplementationVersionName {
		t.Errorf("Modifying System %q", got)
	}
	if got := text(item, tagAttributeModificationTime); !regexp.MustCompile(`^\d{14}\.\d{6}\+0000$`).MatchString(got) {
		t.Errorf("Attribute Modification DateTime %q", got)
	}
	if source, ok := item.Get(tagSourceOfPreviousValues); !ok || source.GetVR() != dataelem.LO {
		t.Error("no Source of Previous Values, which is Type 2")
	}
	modified, err := item.GetSequence(tagModifiedAttributesSequence)
	if err != nil || modified.Length() != 1 {
		t.Fatalf("Modified Attributes Sequence: %v", err)
	}
	changed, err := item.GetSequenceDataset(tagModifiedAttributesSequence, 0)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func noOriginalAttributes(t *testing.T, ds *dataset.Dataset, what string) {
	t.Helper()
	if _, ok := ds.Get(tagOriginalAttributesSequence); ok {
		t.Errorf("%s: an Original Attributes Sequence, with nothing coerced", what)
	}
}

// TestStoreMetadataRecordsCoercion: a palette PNG described as PALETTE
// COLOR is made RGB (PS3.18 10.5.2), and what the metadata gave that the
// server replaced or removed is kept as coerced in the Original Attributes
// Sequence (PS3.3 C.12.1.1.9): the description that changed, the Palette
// Color Lookup Table and the Pixel Padding Value. What the server wrote as
// it was given is not kept; metadata that matches the picture gives no
// sequence.
func TestStoreMetadataRecordsCoercion(t *testing.T) {
	palette := color.Palette{color.RGBA{A: 255}, color.RGBA{R: 255, G: 128, B: 1, A: 255}}
	indexed := raster.NewPaletted(raster.Rect(0, 0, 4, 2), palette)
	indexed.SetColorIndex(1, 0, 1)
	var indexedPNG bytes.Buffer
	if err := png.Encode(&indexedPNG, indexed); err != nil {
		t.Fatal(err)
	}
	true8 := raster.NewRGBA(raster.Rect(0, 0, 4, 2))
	for i := range true8.Pix {
		true8.Pix[i] = 0xFF
	}
	var truePNG bytes.Buffer
	if err := png.Encode(&truePNG, true8); err != nil {
		t.Fatal(err)
	}

	lut := func(t *testing.T, ds *dataset.Dataset) {
		descriptor := binary.LittleEndian.AppendUint16(nil, 2)
		descriptor = binary.LittleEndian.AppendUint16(descriptor, 0)
		descriptor = binary.LittleEndian.AppendUint16(descriptor, 16)
		for i := range 3 {
			if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, uint16(0x1101+i)), dataelem.US, descriptor)); err != nil {
				t.Fatal(err)
			}
			if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, uint16(0x1201+i)), dataelem.OW, []byte{0, 0, 0xFF, 0xFF})); err != nil {
				t.Fatal(err)
			}
		}
		add(t, ds, tag.New(0x0028, 0x1199), dataelem.UI, "1.2.3.4.5")
		us(t, ds, tagPixelPaddingValue, 0)
	}
	paletted := instance(t, "1.2.3.11")
	describe(t, paletted, 2, 4, 1, 8, "PALETTE COLOR")
	lut(t, paletted)
	byReference(t, paletted, tagPixelData, dataelem.OB, "bulk/indexed")
	matching := instance(t, "1.2.3.12")
	describe(t, matching, 2, 4, 3, 8, "RGB")
	byReference(t, matching, tagPixelData, dataelem.OB, "bulk/true")

	backend := &recorder{}
	status, _, raw := postParts(t, NewServer(backend), "/studies", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, paletted, matching)},
		sentPart{"image/png", "bulk/indexed", indexedPNG.Bytes()},
		sentPart{"image/png", "bulk/true", truePNG.Bytes()},
	)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}

	got := reread(t, keptBy(t, backend, "1.2.3.11"))
	if text(got, tagPhotometric) != "RGB" || number(got, tagSamplesPerPixel) != 3 {
		t.Errorf("made %s of %d samples", text(got, tagPhotometric), number(got, tagSamplesPerPixel))
	}
	if pixels := got.GetValue(tagPixelData); !bytes.Equal(pixels[:6], []byte{0, 0, 0, 255, 128, 1}) {
		t.Errorf("pixels %v", pixels)
	}
	removed := append(append([]tag.Tag{}, paletteTags...), tagPixelPaddingValue)
	for _, at := range removed {
		if _, ok := got.Get(at); ok {
			t.Errorf("%s is still there on an RGB image", at)
		}
	}
	old := originalAttributes(t, got, "COERCE")
	if text(old, tagPhotometric) != "PALETTE COLOR" || number(old, tagSamplesPerPixel) != 1 {
		t.Errorf("kept %q of %d samples", text(old, tagPhotometric), number(old, tagSamplesPerPixel))
	}
	for _, at := range append(removed[:3:3], tag.New(0x0028, 0x1199), tag.New(0x0028, 0x1201), tagPixelPaddingValue) {
		if _, ok := old.Get(at); !ok {
			t.Errorf("%s is not kept", at)
		}
	}
	for _, at := range []tag.Tag{tagRows, tagColumns, tagBitsAllocated, tagBitsStored, tagHighBit, tagPixelRepresentation} {
		if _, ok := old.Get(at); ok {
			t.Errorf("%s is kept, and was written as it was given", at)
		}
	}
	if text(old, tag.New(0x0028, 0x1199)) != "1.2.3.4.5" {
		t.Errorf("the palette's UID kept is %q", text(old, tag.New(0x0028, 0x1199)))
	}

	noOriginalAttributes(t, reread(t, keptBy(t, backend, "1.2.3.12")), "matching metadata")
}

// TestStoreMetadataMarksLossy: pixel data kept in a lossy syntax says it
// has lost information (PS3.3 C.7.6.1.1.5): Lossy Image Compression "01"
// and the syntax's Lossy Image Compression Method (C.7.6.1.1.5.1) when the
// metadata gives no 2110; "00" corrected to "01" and recorded as corrected;
// "01" left as it is. No ratio is written. A lossless JPEG, and a reversible
// JPEG 2000 stream in the syntax that may be lossy, are not marked; a video
// is.
func TestStoreMetadataMarksLossy(t *testing.T) {
	gray := make([]byte, 16*16)
	for i := range gray {
		gray[i] = byte(i)
	}
	baseline, err := compress.EncodeJPEGBaseline(gray, 16, 16, 1, 90)
	if err != nil {
		t.Fatal(err)
	}
	lossless, err := compress.EncodeJPEGLossless(gray, 16, 16, 1, 8, 8, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	reversible, err := compress.EncodeJPEG2000Lossless(gray, 16, 16, 1, 8, 8, false, false)
	if err != nil {
		t.Fatal(err)
	}

	type sent struct {
		uid, lossy, media string
		data              []byte
		video             bool
	}
	cases := []sent{
		{"1.2.3.21", "", "image/jpeg", baseline, false},
		{"1.2.3.22", "00", "image/jpeg", baseline, false},
		{"1.2.3.23", "01", "image/jpeg", baseline, false},
		{"1.2.3.24", "", "image/jpeg", lossless, false},
		{"1.2.3.25", "00", "image/jpeg", lossless, false},
		{"1.2.3.26", "", "image/jp2; transfer-syntax=" + uid.MustTransferSyntaxUID("JPEG2000"), reversible, false},
		{"1.2.3.27", "", "video/mp4", []byte("not a real stream; a video is not read"), true},
	}
	var instances []*dataset.Dataset
	parts := []sentPart{{}}
	for _, c := range cases {
		ds := instance(t, c.uid)
		if c.video {
			describe(t, ds, 16, 16, 3, 8, "YBR_PARTIAL_420")
			add(t, ds, tagNumberOfFrames, dataelem.IS, "10")
		}
		if c.lossy != "" {
			add(t, ds, tagLossyCompression, dataelem.CS, c.lossy)
		}
		byReference(t, ds, tagPixelData, dataelem.OB, "bulk/"+c.uid)
		instances = append(instances, ds)
		parts = append(parts, sentPart{c.media, "bulk/" + c.uid, c.data})
	}
	parts[0] = sentPart{mediaDICOMJSON, "", jsonOf(t, instances...)}
	backend := &recorder{}
	status, _, raw := postParts(t, NewServer(backend), "/studies", mediaDICOMJSON, parts...)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}

	for _, c := range []struct {
		uid, syntax, lossy, method string
		corrected                  bool
	}{
		{"1.2.3.21", "JPEGBaseline8Bit", "01", "ISO_10918_1", false},
		{"1.2.3.22", "JPEGBaseline8Bit", "01", "ISO_10918_1", true},
		{"1.2.3.23", "JPEGBaseline8Bit", "01", "", false},
		{"1.2.3.24", "JPEGLosslessSV1", "", "", false},
		{"1.2.3.25", "JPEGLosslessSV1", "00", "", false},
		{"1.2.3.26", "JPEG2000", "", "", false},
		{"1.2.3.27", "MPEG4HP41", "01", "ISO_14496_10", false},
	} {
		kept := keptBy(t, backend, c.uid)
		if got, want := kept.TransferSyntaxUID(), uid.MustTransferSyntaxUID(c.syntax); got != want {
			t.Errorf("%s: syntax %s, want %s", c.uid, got, want)
		}
		if got := strings.TrimSpace(text(kept, tagLossyCompression)); got != c.lossy {
			t.Errorf("%s: Lossy Image Compression %q, want %q", c.uid, got, c.lossy)
		}
		if got := text(kept, tagLossyMethod); got != c.method {
			t.Errorf("%s: Lossy Image Compression Method %q, want %q", c.uid, got, c.method)
		}
		if _, ok := kept.Get(tag.New(0x0028, 0x2112)); ok {
			t.Errorf("%s: a Lossy Image Compression Ratio, which the server does not know", c.uid)
		}
		if !c.corrected {
			noOriginalAttributes(t, kept, c.uid)
			continue
		}
		old := originalAttributes(t, kept, "CORRECT")
		if got := text(old, tagLossyCompression); got != "00" {
			t.Errorf("%s: kept Lossy Image Compression %q", c.uid, got)
		}
	}
}

// TestDescribeMissingBitsAllocated: a stream's precision is held in the
// least Bits Allocated of 8, 16 and 32 that holds it; above 32 is refused.
func TestDescribeMissingBitsAllocated(t *testing.T) {
	for _, c := range []struct{ precision, bits int }{{8, 8}, {12, 16}, {16, 16}, {24, 32}, {32, 32}} {
		ds := dataset.NewDataset()
		d := compress.FrameDescription{FrameHeader: compress.FrameHeader{Columns: 2, Rows: 2, Components: 1,
			Precision: c.precision}, Photometric: "MONOCHROME2"}
		if err := describeMissing(ds, d); err != nil {
			t.Fatalf("%d bits: %v", c.precision, err)
		}
		if got := number(ds, tagBitsAllocated); int(got) != c.bits {
			t.Errorf("%d bits: allocated %d, want %d", c.precision, got, c.bits)
		}
		if number(ds, tagBitsStored) != uint16(c.precision) || number(ds, tagHighBit) != uint16(c.precision-1) {
			t.Errorf("%d bits: stored %d, high bit %d", c.precision, number(ds, tagBitsStored), number(ds, tagHighBit))
		}
	}
	d := compress.FrameDescription{FrameHeader: compress.FrameHeader{Columns: 2, Rows: 2, Components: 1, Precision: 33}}
	if err := describeMissing(dataset.NewDataset(), d); err == nil {
		t.Error("a precision of 33 bits was described")
	}
}
