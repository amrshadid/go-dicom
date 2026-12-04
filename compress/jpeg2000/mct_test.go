package jpeg2000

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
)

// The Part 2 multiple component transformations (mct.go), decoded from
// codestreams this file builds: the codestream components are computed from
// an image with the forward of each transform as Annex J and Kakadu's
// documentation define it, coded losslessly with Part 1's tools, and the
// Part 2 segments written around them. No other implementation available
// here decodes these transforms (OpenJPEG 2.5.4 refuses SGcod's type 2 and
// Apple's ImageIO refuses Rsiz's transformation bit), so each test also pins
// the arithmetic to what the definitions say, not only to a round trip.

// segment is one marker segment: the marker and its body.
type segment struct {
	marker uint16
	body   []byte
}

// part2Stream codes planes, the codestream components, as signed samples of
// depth bits losslessly with Part 1's tools, then declares the codestream
// Part 2 with rsiz, sets SGcod's transformation byte to cod and writes segs
// at the end of the main header.
func part2Stream(t *testing.T, planes [][]int32, w, h, depth int, rsiz uint16, cod byte, segs []segment) []byte {
	t.Helper()
	img := &Image{Width: w, Height: h}
	for _, p := range planes {
		img.Components = append(img.Components, p)
		img.Depths = append(img.Depths, depth)
		img.Signed = append(img.Signed, true)
	}
	cs, err := EncodeWithOptions(img, EncodeOptions{NoComponentTransform: true})
	if err != nil {
		t.Fatal(err)
	}
	return withPart2Segments(cs, rsiz, cod, segs)
}

// withPart2Segments rewrites a codestream's Rsiz and SGcod transformation
// byte and puts segs before its first tile-part.
func withPart2Segments(cs []byte, rsiz uint16, cod byte, segs []segment) []byte {
	out := append([]byte(nil), cs...)
	binary.BigEndian.PutUint16(out[6:], rsiz)
	pos := 2
	for {
		m := binary.BigEndian.Uint16(out[pos:])
		if m == markerSOT {
			break
		}
		if m == markerCOD {
			out[pos+8] = cod
		}
		pos += 2 + int(binary.BigEndian.Uint16(out[pos+2:]))
	}
	var extra []byte
	for _, s := range segs {
		extra = binary.BigEndian.AppendUint16(extra, s.marker)
		extra = binary.BigEndian.AppendUint16(extra, uint16(len(s.body)+2))
		extra = append(extra, s.body...)
	}
	return append(append(out[:pos:pos], extra...), out[pos:]...)
}

// cbdSegment declares n output components of one depth and sign.
func cbdSegment(n, depth int, signed bool) segment {
	b := byte(depth - 1)
	if signed {
		b |= 0x80
	}
	return segment{markerCBD, append(binary.BigEndian.AppendUint16(nil, 0x8000|uint16(n)), b)}
}

// mctSegment writes an array of one segment: kind, element type, index.
func mctSegment(kind, element, index int, values []float64) segment {
	b := binary.BigEndian.AppendUint16(nil, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(element<<10|kind<<8|index))
	b = binary.BigEndian.AppendUint16(b, 0)
	for _, v := range values {
		switch element {
		case mctElementInt16:
			b = binary.BigEndian.AppendUint16(b, uint16(int16(v)))
		case mctElementInt32:
			b = binary.BigEndian.AppendUint32(b, uint32(int32(v)))
		case mctElementFloat32:
			b = binary.BigEndian.AppendUint32(b, math.Float32bits(float32(v)))
		default:
			b = binary.BigEndian.AppendUint64(b, math.Float64bits(v))
		}
	}
	return segment{markerMCT, b}
}

// collection is one component collection of an MCC segment.
type collection struct {
	kind            int
	inputs, outputs []int
	array, offset   int
	reversible      bool
	levels, origin  int // wavelet: levels, origin; array is the kernel
}

// mccSegment writes an MCC segment of the given index.
func mccSegment(index int, cols ...collection) segment {
	b := binary.BigEndian.AppendUint16(nil, 0)
	b = append(b, byte(index))
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(len(cols)))
	list := func(l []int) {
		b = binary.BigEndian.AppendUint16(b, uint16(len(l)))
		for _, c := range l {
			b = append(b, byte(c))
		}
	}
	for _, c := range cols {
		b = append(b, byte(c.kind))
		list(c.inputs)
		list(c.outputs)
		t := c.offset<<8 | c.array
		if c.kind == mccWavelet {
			t |= c.levels << 16
		} else if c.reversible {
			t |= 1 << 16
		}
		b = append(b, byte(t>>16), byte(t>>8), byte(t))
		if c.kind == mccWavelet {
			b = binary.BigEndian.AppendUint32(b, uint32(int32(c.origin)))
		}
	}
	return segment{markerMCC, b}
}

func mcoSegment(stages ...int) segment {
	b := []byte{byte(len(stages))}
	for _, s := range stages {
		b = append(b, byte(s))
	}
	return segment{markerMCO, b}
}

// part2Image is an 8-bit image of n correlated components, w by h.
func part2Image(n, w, h int) [][]int32 {
	planes := make([][]int32, n)
	for c := range planes {
		planes[c] = make([]int32, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				v := 128 + 90*math.Sin(float64(x)/5)*math.Cos(float64(y)/7) + float64(c*9) + float64((x*y+3*c)%13)
				planes[c][y*w+x] = int32(max(0, min(255, v)))
			}
		}
	}
	return planes
}

// decodeStream parses and decodes a codestream, failing the test on error.
func decodeStream(t *testing.T, cs []byte) *Image {
	t.Helper()
	c, err := ParseCodestream(cs)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	img, err := Decode(c)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return img
}

// samePlanes fails the test where got differs from want.
func samePlanes(t *testing.T, got *Image, want [][]int32) {
	t.Helper()
	if len(got.Components) != len(want) {
		t.Fatalf("%d components decoded, want %d", len(got.Components), len(want))
	}
	for c := range want {
		for i := range want[c] {
			if got.Components[c][i] != want[c][i] {
				t.Fatalf("component %d sample %d is %d, want %d", c, i, got.Components[c][i], want[c][i])
			}
		}
	}
}

const rsizMCT = rsizPart2 | rsizExtensionMCT

// TestPart2ReversibleDecorrelationIsKakadusRCT proves the reversible
// decorrelation is read as Kakadu documents it, with Kakadu's own example:
// the matrix 1,1,4 / 0,1,-1 / 1,0,-1 / 0,0,1 over inputs Db, Dr, Y (codestream
// components 1, 2, 0) into outputs B, R, G (2, 0, 1) reconstructs
// G = Y - floor((Db+Dr+2)/4), R = Dr + G, B = Db + G, plus the offsets. The
// codestream components are made from the image by that formula, so the
// decode returning the image exactly is the formula being what is applied.
func TestPart2ReversibleDecorrelationIsKakadusRCT(t *testing.T) {
	w, h := 23, 17
	rgb := part2Image(3, w, h)
	planes := [][]int32{make([]int32, w*h), make([]int32, w*h), make([]int32, w*h)}
	for i := range rgb[0] {
		r, g, b := rgb[0][i]-128, rgb[1][i]-128, rgb[2][i]-128
		db, dr := b-g, r-g
		y := g + int32(math.Floor(float64(db+dr+2)/4))
		planes[0][i], planes[1][i], planes[2][i] = y, db, dr
	}
	cs := part2Stream(t, planes, w, h, 10, rsizMCT, codMCTArray, []segment{
		cbdSegment(3, 8, false),
		mctSegment(mctArrayDecorrelate, mctElementInt16, 1, []float64{1, 1, 4, 0, 1, -1, 1, 0, -1, 0, 0, 1}),
		mctSegment(mctArrayOffset, mctElementInt32, 2, []float64{128, 128, 128}),
		mccSegment(1, collection{kind: mccDecorrelate, inputs: []int{1, 2, 0}, outputs: []int{2, 0, 1},
			array: 1, offset: 2, reversible: true}),
		mcoSegment(1),
	})
	img := decodeStream(t, cs)
	samePlanes(t, img, rgb)
	if img.Depths[0] != 8 || img.Signed[0] {
		t.Fatalf("the image is %d bits signed %v; CBD says 8 unsigned", img.Depths[0], img.Signed[0])
	}
}

// forwardRxform is the forward of a reversible decorrelation: the inverse's
// steps undone in reverse order.
func forwardRxform(steps []int, x []int64) {
	n := len(x)
	for k := n; k >= 0; k-- {
		target := n - 1 - k%n
		row := steps[k*n : (k+1)*n]
		d := int64(row[target])
		negate := d < 0
		if negate {
			d = -d
		}
		var sum int64
		for j, w := range row {
			if j != target {
				sum += int64(w) * x[j]
			}
		}
		r := int64(math.Floor(float64(sum+d/2) / float64(d)))
		if negate {
			x[target] = -x[target] + r
		} else {
			x[target] += r
		}
	}
}

// TestPart2ReversibleDecorrelationFourComponents proves a general reversible
// decorrelation over four components, with weights in every step and a
// negative divisor in the last, which changes the sign of the component it
// updates, comes back exact.
func TestPart2ReversibleDecorrelationFourComponents(t *testing.T) {
	w, h := 16, 13
	img := part2Image(4, w, h)
	steps := []int{
		3, -1, 2, 8,
		1, 2, 4, -2,
		2, 2, 1, 3,
		1, 1, -2, 1,
		-1, 2, 1, -4,
	}
	planes := make([][]int32, 4)
	for c := range planes {
		planes[c] = make([]int32, w*h)
	}
	x := make([]int64, 4)
	for i := 0; i < w*h; i++ {
		for c := range x {
			x[c] = int64(img[c][i]) - 100
		}
		forwardRxform(steps, x)
		for c := range x {
			planes[c][i] = int32(x[c])
		}
	}
	values := make([]float64, len(steps))
	for i, s := range steps {
		values[i] = float64(s)
	}
	cs := part2Stream(t, planes, w, h, 14, rsizMCT, codMCTArray, []segment{
		cbdSegment(4, 8, false),
		mctSegment(mctArrayDecorrelate, mctElementInt32, 3, values),
		mctSegment(mctArrayOffset, mctElementFloat64, 3, []float64{100, 100, 100, 100}),
		mccSegment(7, collection{kind: mccDecorrelate, inputs: []int{0, 1, 2, 3}, outputs: []int{0, 1, 2, 3},
			array: 3, offset: 3, reversible: true}),
		mcoSegment(7),
	})
	samePlanes(t, decodeStream(t, cs), img)
}

// TestPart2IrreversibleMatrix proves an irreversible decorrelation is the
// matrix of outputs by inputs applied to the inputs, offsets added, and that
// it may have more outputs than inputs: three codestream components become
// four, the fourth their weighted sum, as the matrix's last row says.
func TestPart2IrreversibleMatrix(t *testing.T) {
	w, h := 19, 11
	img := part2Image(3, w, h)
	// The inverse is lower triangular with ones on the diagonal, so the
	// forward is integer and the decode exact.
	planes := [][]int32{make([]int32, w*h), make([]int32, w*h), make([]int32, w*h)}
	want := append(part2Image(3, w, h), make([]int32, w*h))
	for i := range img[0] {
		a, b, c := img[0][i]-128, img[1][i]-128, img[2][i]-128
		planes[0][i], planes[1][i], planes[2][i] = a, b-a, c-b
		want[3][i] = int32(math.RoundToEven(0.25*float64(a) + 0.5*float64(b) + 0.25*float64(c) + 128))
	}
	cs := part2Stream(t, planes, w, h, 10, rsizMCT, codMCTArray, []segment{
		cbdSegment(4, 8, false),
		mctSegment(mctArrayDecorrelate, mctElementFloat32, 1, []float64{
			1, 0, 0,
			1, 1, 0,
			1, 1, 1,
			// The fourth output from the inputs: a/4 + b/2 + c/4 in terms of
			// the image, written over a, b-a and c-b.
			1, 0.75, 0.25,
		}),
		mctSegment(mctArrayOffset, mctElementFloat32, 2, []float64{128, 128, 128, 128}),
		mccSegment(1, collection{kind: mccDecorrelate, inputs: []int{0, 1, 2}, outputs: []int{0, 1, 2, 3},
			array: 1, offset: 2}),
		mcoSegment(1),
	})
	samePlanes(t, decodeStream(t, cs), want)
}

// TestPart2DependencyTransforms proves both dependency transforms: each
// output is its input and offset plus the earlier outputs weighted, and in
// the reversible one that sum is divided by the row's diagonal entry and
// rounded, floor((sum + floor(d/2)) / d).
func TestPart2DependencyTransforms(t *testing.T) {
	w, h := 14, 9
	img := part2Image(3, w, h)
	off := []float64{128, 120, 136}
	for _, reversible := range []bool{false, true} {
		planes := [][]int32{make([]int32, w*h), make([]int32, w*h), make([]int32, w*h)}
		var tri []float64
		if reversible {
			tri = []float64{3, 4, -1, 5, 2} // T10, T11=4; T20, T21, T22=2
		} else {
			tri = []float64{1, -1, 2} // T10; T20, T21
		}
		for i := range img[0] {
			o0, o1, o2 := float64(img[0][i]), float64(img[1][i]), float64(img[2][i])
			in0 := o0 - off[0]
			var in1, in2 float64
			if reversible {
				in1 = o1 - off[1] - math.Floor((3*o0+2)/4)
				in2 = o2 - off[2] - math.Floor((-1*o0+5*o1+1)/2)
			} else {
				in1 = o1 - off[1] - o0
				in2 = o2 - off[2] - (-o0 + 2*o1)
			}
			planes[0][i], planes[1][i], planes[2][i] = int32(in0), int32(in1), int32(in2)
		}
		cs := part2Stream(t, planes, w, h, 12, rsizMCT, codMCTArray, []segment{
			cbdSegment(3, 8, false),
			mctSegment(mctArrayDependency, mctElementInt16, 1, tri),
			mctSegment(mctArrayOffset, mctElementInt16, 1, off),
			mccSegment(2, collection{kind: mccDependency, inputs: []int{0, 1, 2}, outputs: []int{0, 1, 2},
				array: 1, offset: 1, reversible: reversible}),
			mcoSegment(2),
		})
		samePlanes(t, decodeStream(t, cs), img)
	}
}

// forwardComponentDWT is a forward 1-D wavelet transform along components,
// with the standard's normalization (the 9/7's high-pass band at a gain of
// two), its subbands in the order a wavelet collection lists them.
func forwardComponentDWT(x []float32, origin, levels int, reversible bool) []float32 {
	cur := append([]float32(nil), x...)
	a, b := origin, origin+len(x)
	var highs [][]float32
	for l := 0; l < levels; l++ {
		if reversible {
			analyze53(cur, a, b, nil)
		} else {
			analyze97(cur, a, b, nil)
		}
		var low, high []float32
		for i := a; i < b; i++ {
			v := cur[i-a]
			if isEven(i) {
				low = append(low, v)
				continue
			}
			if !reversible && b-a > 1 {
				v *= 2 // analyze97 is in OpenJPEG's normalization
			}
			high = append(high, v)
		}
		highs = append([][]float32{high}, highs...)
		cur = low
		a, b = ceilDivFloor(a, 2), ceilDivFloor(b, 2)
	}
	out := cur
	for _, hb := range highs {
		out = append(out, hb...)
	}
	return out
}

// TestPart2WaveletTransform5x3 proves the reversible wavelet collection: the
// inputs are the subbands of a 5/3 transform along the components, from an
// odd origin so that the first component is a high-pass one, over two
// levels; the decode is exact.
func TestPart2WaveletTransform5x3(t *testing.T) {
	w, h, n := 9, 7, 7
	img := part2Image(n, w, h)
	planes := make([][]int32, n)
	for c := range planes {
		planes[c] = make([]int32, w*h)
	}
	vec := make([]float32, n)
	for i := 0; i < w*h; i++ {
		for c := range vec {
			vec[c] = float32(img[c][i] - 128)
		}
		for c, v := range forwardComponentDWT(vec, 3, 2, true) {
			planes[c][i] = int32(v)
		}
	}
	all := []int{0, 1, 2, 3, 4, 5, 6}
	offsets := []float64{128, 128, 128, 128, 128, 128, 128}
	cs := part2Stream(t, planes, w, h, 11, rsizMCT, codMCTWavelet, []segment{
		cbdSegment(n, 8, false),
		mctSegment(mctArrayOffset, mctElementInt16, 9, offsets),
		mccSegment(4, collection{kind: mccWavelet, inputs: all, outputs: all, array: 1, offset: 9,
			levels: 2, origin: 3}),
		mcoSegment(4),
	})
	samePlanes(t, decodeStream(t, cs), img)
}

// TestPart2WaveletNormalization pins the 9/7 along the components to the
// standard's normalization, which Kakadu states as a high-pass gain of two:
// a high-pass band of -2 and a low-pass band of zero synthesize to the
// alternating sequence +1, -1 away from the ends. The decoder's spatial 9/7
// is in OpenJPEG's normalization, half that, and taking it for the component
// axis would give +0.5, -0.5.
func TestPart2WaveletNormalization(t *testing.T) {
	n := 16
	v := make([]float32, n)
	for i := n / 2; i < n; i++ {
		v[i] = -2
	}
	var s scratch
	componentSynthesis(v, 0, 1, false, &s)
	for i := 4; i < n-4; i++ {
		want := float32(1)
		if i%2 == 1 {
			want = -1
		}
		if math.Abs(float64(v[i]-want)) > 1e-4 {
			t.Fatalf("component %d synthesizes to %v, want %v (all: %v)", i, v[i], want, v)
		}
	}
}

// TestPart2WaveletTransform9x7 proves the irreversible wavelet collection
// over two levels decodes within one of the image: the codestream components
// are rounded to integers to be coded, which is all the loss there is.
func TestPart2WaveletTransform9x7(t *testing.T) {
	w, h, n := 8, 6, 9
	img := part2Image(n, w, h)
	planes := make([][]int32, n)
	for c := range planes {
		planes[c] = make([]int32, w*h)
	}
	vec := make([]float32, n)
	for i := 0; i < w*h; i++ {
		for c := range vec {
			vec[c] = float32(img[c][i] - 128)
		}
		for c, v := range forwardComponentDWT(vec, 0, 2, false) {
			planes[c][i] = int32(math.RoundToEven(float64(v)))
		}
	}
	all := []int{0, 1, 2, 3, 4, 5, 6, 7, 8}
	cs := part2Stream(t, planes, w, h, 11, rsizMCT, codMCTWavelet, []segment{
		cbdSegment(n, 8, false),
		mctSegment(mctArrayOffset, mctElementFloat32, 1, []float64{128, 128, 128, 128, 128, 128, 128, 128, 128}),
		mccSegment(1, collection{kind: mccWavelet, inputs: all, outputs: all, array: 0, offset: 1, levels: 2}),
		mcoSegment(1),
	})
	got := decodeStream(t, cs)
	for c := range img {
		for i := range img[c] {
			if d := got.Components[c][i] - img[c][i]; d > 1 || d < -1 {
				t.Fatalf("component %d sample %d is %d, want %d within one", c, i, got.Components[c][i], img[c][i])
			}
		}
	}
}

// TestPart2StagesAndCollections proves two stages run in MCO's order, the
// second reading the first's outputs, with two collections in a stage, the
// inputs permuted, and an output no collection writes left zero: stage one
// is a reversible dependency over components 2, 0 (in that order), passing 1
// through; stage two is an irreversible matrix over its outputs 0 and 1 into
// image components 1 and 0 (swapped) and a null collection adding an offset
// to component 2. Image component 3 is written by nothing.
func TestPart2StagesAndCollections(t *testing.T) {
	w, h := 10, 8
	img := part2Image(3, w, h)
	a, b, c := img[0], img[1], img[2]
	// Stage two's matrix swaps its inputs into outputs 1 and 0 and doubles
	// one: image 1 = 2*s0, image 0 = s1. So s0 = image1/2 needs image 1 even.
	want := [][]int32{make([]int32, w*h), make([]int32, w*h), make([]int32, w*h), make([]int32, w*h)}
	planes := [][]int32{make([]int32, w*h), make([]int32, w*h), make([]int32, w*h)}
	for i := range a {
		want[0][i], want[1][i], want[2][i] = a[i], 2*(b[i]/2), c[i]
		s0, s1, s2 := want[1][i]/2, want[0][i], want[2][i]-50 // stage one's outputs
		// Stage one: dependency over inputs (codestream 2, codestream 0) to
		// outputs (0, 1): out0 = in0, out1 = floor((1*out0 + 1)/2) + in1.
		planes[2][i] = s0
		planes[0][i] = s1 - int32(math.Floor(float64(s0+1)/2))
		planes[1][i] = s2
	}
	cs := part2Stream(t, planes, w, h, 10, rsizMCT, codMCTArray, []segment{
		cbdSegment(4, 8, false),
		mctSegment(mctArrayDependency, mctElementInt16, 1, []float64{1, 2}),
		mctSegment(mctArrayDecorrelate, mctElementFloat32, 1, []float64{2, 0, 0, 1}),
		mctSegment(mctArrayOffset, mctElementInt16, 5, []float64{50}),
		mccSegment(10,
			collection{kind: mccDependency, inputs: []int{2, 0}, outputs: []int{0, 1}, array: 1, reversible: true},
			collection{kind: mccDecorrelate, inputs: []int{1}, outputs: []int{2}}),
		mccSegment(11,
			collection{kind: mccDecorrelate, inputs: []int{0, 1}, outputs: []int{1, 0}, array: 1},
			collection{kind: mccDecorrelate, inputs: []int{2}, outputs: []int{2}, offset: 5}),
		mcoSegment(10, 11),
	})
	samePlanes(t, decodeStream(t, cs), want)
}

// TestPart2WithoutStages proves a Part 2 codestream that declares outputs
// but applies no stage maps its codestream components to them as Part 1
// does, level shifted.
func TestPart2WithoutStages(t *testing.T) {
	w, h := 12, 10
	img := part2Image(2, w, h)
	planes := [][]int32{make([]int32, w*h), make([]int32, w*h)}
	for c := range img {
		for i, v := range img[c] {
			planes[c][i] = v - 128
		}
	}
	// The components are coded signed; declare them unsigned, as a Part 1
	// codestream of this image would, so the level shift applies.
	cs := part2Stream(t, planes, w, h, 8, rsizMCT, codMCTArray, []segment{cbdSegment(2, 8, false)})
	for i := 0; i < 2; i++ {
		cs[42+3*i] &^= 0x80 // Ssiz of component i: unsigned
	}
	samePlanes(t, decodeStream(t, cs), img)
}

// TestPart2Refusals proves what is outside Annex J, or malformed, is refused
// before anything is decoded, and the unsupported by name.
func TestPart2Refusals(t *testing.T) {
	w, h := 8, 8
	planes := [][]int32{make([]int32, w*h), make([]int32, w*h), make([]int32, w*h)}
	all := []int{0, 1, 2}
	base := func(extra ...segment) []segment {
		return append([]segment{cbdSegment(3, 8, false)}, extra...)
	}
	cases := []struct {
		name        string
		rsiz        uint16
		cod         byte
		segs        []segment
		unsupported string
		message     string
	}{
		{name: "an arbitrary transformation kernel", rsiz: rsizPart2 | 0x0040, cod: 0,
			unsupported: "arbitrary transformation kernels"},
		{name: "the non-linear point transform", rsiz: rsizPart2 | rsizExtensionMCT | 0x0200, cod: 0,
			unsupported: "non-linear point"},
		{name: "an ATK kernel in a wavelet collection", rsiz: rsizMCT, cod: codMCTWavelet,
			segs:        base(mccSegment(1, collection{kind: mccWavelet, inputs: all, outputs: all, array: 2, levels: 1}), mcoSegment(1)),
			unsupported: "arbitrary kernel 2"},
		{name: "a transform type Annex J does not define", rsiz: rsizMCT, cod: codMCTArray,
			segs:        base(mccSegment(1, collection{kind: 2, inputs: all, outputs: all}), mcoSegment(1)),
			unsupported: "transformation type 2"},
		{name: "segments without Rsiz's bit", rsiz: rsizPart2, cod: codMCTArray,
			segs: base(mcoSegment()), message: "does not declare"},
		{name: "a stage no MCC defines", rsiz: rsizMCT, cod: codMCTArray,
			segs: base(mcoSegment(3)), message: "no segment defines"},
		{name: "a divisor not a power of two", rsiz: rsizMCT, cod: codMCTArray,
			segs: base(mctSegment(mctArrayDecorrelate, mctElementInt16, 1, []float64{1, 1, 3, 0, 1, -1, 1, 0, -1, 0, 0, 1}),
				mccSegment(1, collection{kind: mccDecorrelate, inputs: all, outputs: all, array: 1, reversible: true}), mcoSegment(1)),
			message: "divides by 3"},
		{name: "offsets for too few outputs", rsiz: rsizMCT, cod: codMCTArray,
			segs: base(mctSegment(mctArrayOffset, mctElementInt16, 1, []float64{1, 2}),
				mccSegment(1, collection{kind: mccDecorrelate, inputs: all, outputs: all, offset: 1}), mcoSegment(1)),
			message: "offset array of 2"},
		{name: "a stage reading a component that is not there", rsiz: rsizMCT, cod: codMCTArray,
			segs:    base(mccSegment(1, collection{kind: mccDecorrelate, inputs: []int{0, 1, 5}, outputs: all}), mcoSegment(1)),
			message: "reads component 5"},
		{name: "a NaN in an array", rsiz: rsizMCT, cod: codMCTArray,
			segs: base(mctSegment(mctArrayDecorrelate, mctElementFloat64, 1, []float64{math.NaN(), 0, 0, 0, 1, 0, 0, 0, 1}),
				mccSegment(1, collection{kind: mccDecorrelate, inputs: all, outputs: all, array: 1}), mcoSegment(1)),
			message: "NaN"},
	}
	for _, tc := range cases {
		cs := part2Stream(t, planes, w, h, 9, tc.rsiz, tc.cod, tc.segs)
		c, err := ParseCodestream(cs)
		if err == nil {
			_, err = Decode(c)
		}
		if err == nil {
			t.Errorf("%s: decoded", tc.name)
			continue
		}
		var unsupported *ErrUnsupported
		if tc.unsupported != "" {
			if !errors.As(err, &unsupported) || !strings.Contains(err.Error(), tc.unsupported) {
				t.Errorf("%s: %v, want an ErrUnsupported naming %q", tc.name, err, tc.unsupported)
			}
			continue
		}
		if !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: %v, want it to say %q", tc.name, err, tc.message)
		}
	}
}

// TestPart2MCTSeries proves an array split over several MCT segments, as one
// larger than a segment holds must be, is assembled in Zmct's order, and
// that a series missing a segment is refused.
func TestPart2MCTSeries(t *testing.T) {
	scope := newMCTScope()
	part := func(z int, values ...int16) []byte {
		b := binary.BigEndian.AppendUint16(nil, uint16(z))
		b = binary.BigEndian.AppendUint16(b, uint16(mctArrayOffset<<8|4))
		if z == 0 {
			b = binary.BigEndian.AppendUint16(b, 2) // the last segment is Zmct 2
		}
		for _, v := range values {
			b = binary.BigEndian.AppendUint16(b, uint16(v))
		}
		return b
	}
	for _, p := range [][]byte{part(0, 1, 2), part(2, 5), part(1, -3, 4)} {
		if err := parseMCT(scope, p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := scope.arrays[mctKey{kind: mctArrayOffset, index: 4}].values()
	if err != nil {
		t.Fatal(err)
	}
	want := []float64{1, 2, -3, 4, 5}
	if len(got) != len(want) {
		t.Fatalf("assembled %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("assembled %v, want %v", got, want)
		}
	}

	missing := newMCTScope()
	_ = parseMCT(missing, part(0, 1))
	_ = parseMCT(missing, part(2, 1))
	if _, err := missing.arrays[mctKey{kind: mctArrayOffset, index: 4}].values(); err == nil {
		t.Fatal("assembled a series missing its segment 1")
	}
}
