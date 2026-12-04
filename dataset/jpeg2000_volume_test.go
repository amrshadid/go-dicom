package dataset_test

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress/jpeg2000"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
)

// part2Volume codes the frames of a native 8-bit grayscale image as the
// components of one codestream declared Part 2 in Rsiz, as PS3.5 A.4.4 lets
// 1.2.840.10008.1.2.4.92 hold a multi-frame image.
func part2Volume(t *testing.T, px []byte, columns, rows, frames int) []byte {
	t.Helper()
	img := &jpeg2000.Image{Width: columns, Height: rows}
	for f := 0; f < frames; f++ {
		plane := make([]int32, columns*rows)
		for i := range plane {
			plane[i] = int32(px[f*columns*rows+i])
		}
		img.Components = append(img.Components, plane)
		img.Depths = append(img.Depths, 8)
		img.Signed = append(img.Signed, false)
	}
	cs, err := jpeg2000.EncodeWithOptions(img, jpeg2000.EncodeOptions{NoComponentTransform: true})
	if err != nil {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint16(cs[6:], 0x8000) // Rsiz: Part 2
	return cs
}

// encapsulatedValue is Pixel Data of the given fragments with an empty Basic
// Offset Table (PS3.5 A.4).
func encapsulatedValue(fragments ...[]byte) []byte {
	out := []byte{0xFE, 0xFF, 0x00, 0xE0, 0, 0, 0, 0}
	for _, f := range fragments {
		if len(f)%2 == 1 {
			f = append(append([]byte(nil), f...), 0)
		}
		out = append(out, 0xFE, 0xFF, 0x00, 0xE0)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(f)))
		out = append(out, f...)
	}
	return append(out, 0xFE, 0xFF, 0xDD, 0xE0, 0, 0, 0, 0)
}

// holdPixelData makes ds hold value as encapsulated Pixel Data in syntax.
func holdPixelData(t *testing.T, ds *dataset.Dataset, syntax string, value []byte) {
	t.Helper()
	elem, _ := ds.Get(tagPixels)
	elem.SetVR(dataelem.OB)
	if err := ds.SetValue(tagPixels, value); err != nil {
		t.Fatal(err)
	}
	ds.SetTransferSyntaxUID(syntax)
}

// TestPart2VolumeDecodes proves a multi-frame image held in
// 1.2.840.10008.1.2.4.92 as one codestream whose components are its frames
// decodes to its frames in order, whether the codestream is one fragment or
// split across two, and that one whose components are not the data set's
// frames is refused.
func TestPart2VolumeDecodes(t *testing.T) {
	const columns, rows, frames = 13, 11, 4
	for _, split := range []bool{false, true} {
		ds, px := nativeImage(columns, rows, 1, frames, 8, 8, false, "MONOCHROME2", 0)
		cs := part2Volume(t, px, columns, rows, frames)
		value := encapsulatedValue(cs)
		if split {
			value = encapsulatedValue(cs[:len(cs)/2], cs[len(cs)/2:])
		}
		holdPixelData(t, ds, "1.2.840.10008.1.2.4.92", value)
		got, err := ds.DecodedPixelData()
		if err != nil {
			t.Fatalf("split %v: %v", split, err)
		}
		if !bytes.Equal(got, px) {
			t.Errorf("split %v: the frames decode to other samples", split)
		}
	}

	ds, px := nativeImage(columns, rows, 1, frames, 8, 8, false, "MONOCHROME2", 0)
	holdPixelData(t, ds, "1.2.840.10008.1.2.4.93", encapsulatedValue(part2Volume(t, px, columns, rows, frames-1)))
	if _, err := ds.DecodedPixelData(); err == nil || !strings.Contains(err.Error(), "3 frames") {
		t.Errorf("a codestream of 3 frames for 4: %v", err)
	}
}

// TestPart2FramePerCodestreamDecodes proves a multi-frame image held in
// 1.2.840.10008.1.2.4.92 with each frame its own codestream, as .90 holds
// them, decodes by the ordinary path.
func TestPart2FramePerCodestreamDecodes(t *testing.T) {
	const columns, rows, frames = 9, 7, 3
	ds, px := nativeImage(columns, rows, 1, frames, 8, 8, false, "MONOCHROME2", 0)
	var fragments [][]byte
	for f := 0; f < frames; f++ {
		fragments = append(fragments, part2Volume(t, px[f*columns*rows:(f+1)*columns*rows], columns, rows, 1))
	}
	holdPixelData(t, ds, "1.2.840.10008.1.2.4.92", encapsulatedValue(fragments...))
	got, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, px) {
		t.Error("the frames decode to other samples")
	}
}
