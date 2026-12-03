package jpeg2000

import (
	"encoding/binary"
	"testing"
)

// rawSegments is the bytes of segs as they stand in a codestream.
func rawSegments(segs ...segment) []byte {
	var b []byte
	for _, s := range segs {
		b = binary.BigEndian.AppendUint16(b, s.marker)
		b = binary.BigEndian.AppendUint16(b, uint16(len(s.body)+2))
		b = append(b, s.body...)
	}
	return b
}

// FuzzPart2Segments runs the parser and the decoder on a small lossless
// codestream whose Rsiz, SGcod transformation byte and the bytes before its
// first tile-part come from the fuzzer: the CBD, MCT, MCC and MCO segments
// carry counts, indices, array sizes, element types, wavelet levels and
// origins, and each can drive an allocation or an index. The seeds are the
// segments the Part 2 tests decode. Any error is fine; a panic, or an image
// that does not have the components it declares or whose planes are not the
// size it claims, is not.
func FuzzPart2Segments(f *testing.F) {
	const w, h = 9, 7
	img := &Image{Width: w, Height: h}
	for _, p := range part2Image(3, w, h) {
		for i := range p {
			p[i] -= 128
		}
		img.Components = append(img.Components, p)
		img.Depths = append(img.Depths, 10)
		img.Signed = append(img.Signed, true)
	}
	base, err := EncodeWithOptions(img, EncodeOptions{NoComponentTransform: true})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(uint16(rsizMCT), byte(codMCTArray), rawSegments(
		cbdSegment(3, 8, false),
		mctSegment(mctArrayDecorrelate, mctElementInt16, 1, []float64{1, 1, 4, 0, 1, -1, 1, 0, -1, 0, 0, 1}),
		mccSegment(0, collection{kind: mccDecorrelate, inputs: []int{1, 2, 0}, outputs: []int{2, 0, 1}, array: 1, reversible: true}),
		mcoSegment(0)))
	f.Add(uint16(rsizMCT), byte(codMCTArray), rawSegments(
		cbdSegment(4, 8, false),
		mctSegment(mctArrayDependency, mctElementInt32, 1, []float64{1, 2}),
		mctSegment(mctArrayDecorrelate, mctElementFloat64, 2, []float64{2, 0, 0, 1}),
		mctSegment(mctArrayOffset, mctElementFloat32, 5, []float64{50}),
		mccSegment(10,
			collection{kind: mccDependency, inputs: []int{2, 0}, outputs: []int{0, 1}, array: 1, reversible: true},
			collection{kind: mccDecorrelate, inputs: []int{1}, outputs: []int{2}}),
		mccSegment(11,
			collection{kind: mccDecorrelate, inputs: []int{0, 1}, outputs: []int{1, 0}, array: 2},
			collection{kind: mccDecorrelate, inputs: []int{2}, outputs: []int{2}, offset: 5}),
		mcoSegment(10, 11)))
	f.Add(uint16(rsizMCT), byte(codMCTWavelet|codMCTArray), rawSegments(
		cbdSegment(3, 8, false),
		mccSegment(1, collection{kind: mccWavelet, inputs: []int{0, 1, 2}, outputs: []int{0, 1, 2}, array: 1, levels: 2, origin: 3}),
		mcoSegment(1)))
	f.Add(uint16(rsizMCT), byte(codMCTArray), rawSegments(cbdSegment(2, 8, false)))
	f.Add(uint16(rsizPart2), byte(1), []byte{})

	f.Fuzz(func(t *testing.T, rsiz uint16, cod byte, segs []byte) {
		cs := append([]byte(nil), base...)
		binary.BigEndian.PutUint16(cs[6:], rsiz)
		pos := 2
		for binary.BigEndian.Uint16(cs[pos:]) != markerSOT {
			if binary.BigEndian.Uint16(cs[pos:]) == markerCOD {
				cs[pos+8] = cod
			}
			pos += 2 + int(binary.BigEndian.Uint16(cs[pos+2:]))
		}
		cs = append(append(cs[:pos:pos], segs...), base[pos:]...)
		c, err := ParseCodestream(cs)
		if err != nil {
			return
		}
		got, err := Decode(c)
		if err != nil {
			return
		}
		if len(got.Components) != len(c.ImageComponents()) {
			t.Fatalf("%d components decoded of the %d declared", len(got.Components), len(c.ImageComponents()))
		}
		for i, plane := range got.Components {
			if cw, ch := got.ComponentSize(i); len(plane) != cw*ch || cw > got.Width || ch > got.Height {
				t.Fatalf("component %d has %d samples for a %dx%d image", i, len(plane), got.Width, got.Height)
			}
		}
	})
}
