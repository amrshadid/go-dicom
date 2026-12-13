package multiframe_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

func ul(values ...uint32) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, values)
	return b.Bytes()
}

func fd(values ...float64) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, values)
	return b.Bytes()
}

// enhancedCT is a Legacy Converted Enhanced CT of n frames, each frame's
// samples ending with its number.
func enhancedCT(t *testing.T, n int) *dataset.Dataset {
	t.Helper()
	var frames []*dataset.Dataset
	for i := 1; i <= n; i++ {
		frames = append(frames, ctImage(t, i, float64(i)*2.5))
	}
	ds, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

// identifier is an Identifier holding one Frame Range Key.
func identifier(t *testing.T, g, e uint16, vr dataelem.VR, value []byte) multiframe.FrameRange {
	t.Helper()
	id := dataset.NewDataset()
	_ = id.Add(dataelem.NewDataElement(tag.New(g, e), vr, value))
	r, err := multiframe.FrameRangeOf(id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestFrameRangeKeys: each key gives the Frame List PS3.4 Y.3.2.1 defines,
// the standard's own Calculated Frame List example included.
func TestFrameRangeKeys(t *testing.T) {
	src := dataset.NewDataset()
	_ = src.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "25"))
	_ = src.Add(dataelem.NewDataElement(tag.New(0x0018, 0x1063), dataelem.DS, "100"))
	for _, c := range []struct {
		name string
		r    multiframe.FrameRange
		want []int
	}{
		{"simple", identifier(t, 0x0008, 0x1161, dataelem.UL, ul(2, 5)), []int{2, 5}},
		{"calculated, Y.3.2.1.2's example", identifier(t, 0x0008, 0x1162, dataelem.UL, ul(2, 9, 3, 12, 0xFFFFFFFF, 5)), []int{2, 5, 8, 12, 17, 22}},
		{"calculated, a sub-range past the end ignored", identifier(t, 0x0008, 0x1162, dataelem.UL, ul(1, 2, 1, 30, 40, 1)), []int{1, 2}},
		{"time, ends included", identifier(t, 0x0008, 0x1163, dataelem.FD, fd(0.1, 0.3)), []int{2, 3, 4}},
	} {
		got, err := c.r.Frames(src)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	for _, c := range []struct {
		name string
		r    multiframe.FrameRange
	}{
		{"simple, past the end", identifier(t, 0x0008, 0x1161, dataelem.UL, ul(2, 26))},
		{"simple, not increasing", identifier(t, 0x0008, 0x1161, dataelem.UL, ul(5, 2))},
		{"calculated, overlapping", identifier(t, 0x0008, 0x1162, dataelem.UL, ul(1, 5, 1, 3, 6, 1))},
		{"calculated, increment 0", identifier(t, 0x0008, 0x1162, dataelem.UL, ul(1, 5, 0))},
		{"calculated, not triples", identifier(t, 0x0008, 0x1162, dataelem.UL, ul(1, 5))},
		{"time, covering nothing", identifier(t, 0x0008, 0x1163, dataelem.FD, fd(10, 11))},
	} {
		var re *multiframe.FrameRangeError
		if _, err := c.r.Frames(src); !errors.As(err, &re) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	none := dataset.NewDataset()
	_ = none.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "3"))
	if _, err := identifier(t, 0x0008, 0x1163, dataelem.FD, fd(0, 1)).Frames(none); err == nil {
		t.Error("a Time Range of an instance with no frame timing")
	}
	two := dataset.NewDataset()
	_ = two.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1161), dataelem.UL, ul(1)))
	_ = two.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1163), dataelem.FD, fd(0, 1)))
	if _, err := multiframe.FrameRangeOf(two); err == nil {
		t.Error("an Identifier with two Frame Range Keys")
	}
}

// TestExtractFramesFromAnEnhancedCT: frames 2 and 5 of six make an instance
// of the same class, series and study, with a new SOP Instance UID, two
// frames whose samples are those of frames 2 and 5, their two Per-Frame
// Functional Groups items, a Frame Extraction Sequence naming the source and
// the list, and the extracting equipment.
func TestExtractFramesFromAnEnhancedCT(t *testing.T) {
	src := enhancedCT(t, 6)
	src.SetTransferSyntaxUID(uid.ExplicitVRLittleEndian().String())
	out, err := multiframe.ExtractFrames(src, identifier(t, 0x0008, 0x1161, dataelem.UL, ul(2, 5)), multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range [][2]uint16{{0x0008, 0x0016}, {0x0020, 0x000D}, {0x0020, 0x000E}} {
		if get(out, g[0], g[1]) != get(src, g[0], g[1]) {
			t.Errorf("(%04X,%04X) %q, the source's %q", g[0], g[1], get(out, g[0], g[1]), get(src, g[0], g[1]))
		}
	}
	if get(out, 0x0008, 0x0018) == get(src, 0x0008, 0x0018) || get(out, 0x0008, 0x0018) == "" {
		t.Error("the SOP Instance UID is not new")
	}
	if get(out, 0x0028, 0x0008) != "2" {
		t.Errorf("Number of Frames %q", get(out, 0x0028, 0x0008))
	}
	px, _ := out.Get(tag.New(0x7FE0, 0x0010))
	b, _ := px.Bytes()
	// Each frame is six 16-bit samples, the last its frame number.
	if len(b) != 24 || binary.LittleEndian.Uint16(b[10:]) != 2 || binary.LittleEndian.Uint16(b[22:]) != 5 {
		t.Errorf("Pixel Data % x", b)
	}
	per := out.Items(tag.New(0x5200, 0x9230))
	srcPer := src.Items(tag.New(0x5200, 0x9230))
	if len(per) != 2 || dataset.Diff(per[0], srcPer[1], dataset.DiffOptions{}) != nil ||
		dataset.Diff(per[1], srcPer[4], dataset.DiffOptions{}) != nil {
		t.Errorf("Per-Frame Functional Groups: %d items, not frames 2 and 5's", len(per))
	}
	fx := out.Items(tag.New(0x0008, 0x1164))
	if len(fx) != 1 || get(fx[0], 0x0008, 0x1167) != get(src, 0x0008, 0x0018) {
		t.Fatalf("Frame Extraction Sequence %v", fx)
	}
	if e, ok := fx[0].Get(tag.New(0x0008, 0x1161)); !ok {
		t.Error("no Simple Frame List in the Frame Extraction item")
	} else if v, _ := e.Bytes(); !bytes.Equal(v, ul(2, 5)) {
		t.Errorf("Simple Frame List % x", v)
	}
	eq := out.Items(tag.New(0x0018, 0xA001))
	if len(eq) == 0 {
		t.Fatal("no Contributing Equipment Sequence")
	}
	purpose := eq[len(eq)-1].Items(tag.New(0x0040, 0xA170))
	if len(purpose) != 1 || get(purpose[0], 0x0008, 0x0100) != "109105" {
		t.Errorf("the equipment's purpose %v", purpose)
	}

	// Extracting from the extracted instance appends a second item.
	again, err := multiframe.ExtractFrames(out, identifier(t, 0x0008, 0x1161, dataelem.UL, ul(2)), multiframe.Options{SOPInstanceUID: "1.2.3.4"})
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Items(tag.New(0x0008, 0x1164))) != 2 || get(again, 0x0008, 0x0018) != "1.2.3.4" {
		t.Error("a second extraction did not append its item, or took another UID")
	}

	if _, ok := outsidetools.FindDciodvfy(); ok {
		dir := t.TempDir()
		before := verify(t, filepath.Join(dir, "src.dcm"), src)
		after := verify(t, filepath.Join(dir, "out.dcm"), out)
		for _, e := range after.Errors {
			if !contains(before.Errors, e) {
				t.Errorf("dciodvfy: an error the source does not have: %s", e)
			}
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// verify writes ds and runs dciodvfy on it.
func verify(t *testing.T, path string, ds *dataset.Dataset) outsidetools.DciodvfyResult {
	t.Helper()
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return outsidetools.Verify(t, path)
}

// TestExtractFramesKeepsFrameVectorsAndTiming: of a multi-frame with Frame
// Time and an NM-style vector named by Frame Increment Pointer, frames 1, 2
// and 4 keep their vector values; the uneven spacing turns Frame Time into a
// Frame Time Vector, which the pointer then names. Concatenation and
// private attributes are left out, and frames bit-packed at one bit are
// copied bit by bit.
func TestExtractFramesKeepsFrameVectorsAndTiming(t *testing.T) {
	src := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, v any) {
		if err := src.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	add(0x0008, 0x0016, dataelem.UI, "1.2.840.10008.5.1.4.1.1.66.4\x00")
	add(0x0008, 0x0018, dataelem.UI, "1.2.3.5\x00")
	add(0x0028, 0x0008, dataelem.IS, "4 ")
	add(0x0028, 0x0002, dataelem.US, []byte{1, 0})
	add(0x0028, 0x0010, dataelem.US, []byte{1, 0})
	add(0x0028, 0x0011, dataelem.US, []byte{3, 0})
	add(0x0028, 0x0100, dataelem.US, []byte{1, 0})
	add(0x0018, 0x1063, dataelem.DS, "40")
	add(0x0028, 0x0009, dataelem.AT, []byte{0x18, 0x00, 0x63, 0x10, 0x54, 0x00, 0x10, 0x00})
	add(0x0054, 0x0010, dataelem.US, []byte{1, 0, 2, 0, 3, 0, 4, 0})
	add(0x0020, 0x9161, dataelem.UI, "1.2.3.6\x00")
	add(0x0009, 0x0010, dataelem.LO, "PRIVATE ")
	// Four frames of three bits, least significant bit first: 1,0,1;
	// 1,1,0; 1,0,0; 0,1,1.
	add(0x7FE0, 0x0010, dataelem.OB, []byte{0b01_011_101, 0b0000_110_0})
	src.SetTransferSyntaxUID(uid.ExplicitVRLittleEndian().String())

	out, err := multiframe.ExtractFrames(src, identifier(t, 0x0008, 0x1161, dataelem.UL, ul(1, 2, 4)), multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	vector, _ := out.Get(tag.New(0x0054, 0x0010))
	if b, _ := vector.Bytes(); !bytes.Equal(b, []byte{1, 0, 2, 0, 4, 0}) {
		t.Errorf("Energy Window Vector % x", b)
	}
	if _, ok := out.Get(tag.New(0x0018, 0x1063)); ok {
		t.Error("Frame Time kept for unevenly spaced frames")
	}
	if v := out.Values(tag.New(0x0018, 0x1065)); !reflect.DeepEqual(v, []string{"0", "40", "80"}) {
		t.Errorf("Frame Time Vector %v", v)
	}
	pointer, _ := out.Get(tag.New(0x0028, 0x0009))
	if b, _ := pointer.Bytes(); !bytes.Equal(b, []byte{0x18, 0x00, 0x65, 0x10, 0x54, 0x00, 0x10, 0x00}) {
		t.Errorf("Frame Increment Pointer % x", b)
	}
	for _, g := range [][2]uint16{{0x0020, 0x9161}, {0x0009, 0x0010}} {
		if _, ok := out.Get(tag.New(g[0], g[1])); ok {
			t.Errorf("(%04X,%04X) kept", g[0], g[1])
		}
	}
	px, _ := out.Get(tag.New(0x7FE0, 0x0010))
	if b, _ := px.Bytes(); !bytes.Equal(b, wantBits(t)) {
		t.Errorf("Pixel Data %08b", b)
	}

	// Evenly spaced frames keep Frame Time, multiplied.
	even, err := multiframe.ExtractFrames(src, identifier(t, 0x0008, 0x1162, dataelem.UL, ul(1, 4, 2)), multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if v := even.Values(tag.New(0x0018, 0x1063)); len(v) != 1 || v[0] != "80" {
		t.Errorf("Frame Time %v", v)
	}
}

// wantBits is frames 1, 2 and 4 of TestExtractFramesKeepsFrameVectorsAndTiming
// packed again, least significant bit first: frames 1,0,1; 1,1,0; 0,1,1.
func wantBits(t *testing.T) []byte {
	t.Helper()
	bits := []int{1, 0, 1, 1, 1, 0, 0, 1, 1}
	out := make([]byte, 2)
	for i, b := range bits {
		if b == 1 {
			out[i/8] |= 1 << (i % 8)
		}
	}
	return out
}

// TestExtractEncapsulatedFrames: compressed frames are copied as they are,
// one fragment each, with a Basic Offset Table; the Extended Offset Table is
// left out. A video syntax is refused.
func TestExtractEncapsulatedFrames(t *testing.T) {
	frames := [][]byte{[]byte("frame-1\xff\xd9"), []byte("frame-2\xff\xd9"), []byte("frame-3\xff\xd9")}
	enc, err := compress.EncapsulateFrames(frames, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	src := dataset.NewDataset()
	_ = src.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.7\x00"))
	_ = src.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "3 "))
	_ = src.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0001), dataelem.OV, make([]byte, 24)))
	_ = src.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, enc))
	src.SetTransferSyntaxUID(uid.MustTransferSyntaxUID("JPEGBaseline8Bit"))

	out, err := multiframe.ExtractFrames(src, identifier(t, 0x0008, 0x1161, dataelem.UL, ul(1, 3)), multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.Get(tag.New(0x7FE0, 0x0001)); ok {
		t.Error("the Extended Offset Table was kept")
	}
	out.SetTransferSyntaxUID(src.TransferSyntaxUID())
	for i, want := range []string{"frame-1", "frame-3"} {
		got, err := out.GetEncapsulatedFrame(i)
		if err != nil || !strings.HasPrefix(string(got), want) {
			t.Errorf("frame %d: %q, %v", i+1, got, err)
		}
	}

	src.SetTransferSyntaxUID(uid.MustTransferSyntaxUID("MPEG4HP41"))
	if _, err := multiframe.ExtractFrames(src, identifier(t, 0x0008, 0x1161, dataelem.UL, ul(1)), multiframe.Options{}); err == nil {
		t.Error("frames extracted from video")
	}
}
