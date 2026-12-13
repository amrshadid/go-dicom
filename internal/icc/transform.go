package icc

import (
	"fmt"
	"math"
	"sync"
)

// outSteps is the number of entries of each of a destination's two output
// tables, from linear light to an 8-bit value: one over 0 to 1, and one
// over 0 to 1/256, where a gamma curve rises too steeply for the first.
// Between them no entry is more than a tenth of a level from the next.
const (
	outSteps = 1 << 16
	fineTop  = 1.0 / 256
)

// destination is a built-in space made ready to convert into.
type destination struct {
	profile *Profile
	inverse [3][3]float64 // PCS XYZ to linear RGB
	whiteY  float64       // the Y of linear white, for gray
	out     []uint8       // linear light, by outSteps-1, to the device value
	fine    []uint8       // linear light below fineTop, by fineTop/(outSteps-1)
}

// encode maps linear light to the destination's 8-bit value, clipped.
func (d *destination) encode(v float32) uint8 {
	switch {
	case !(v > 0):
		return d.out[0]
	case v >= 1:
		return d.out[outSteps-1]
	case v < fineTop:
		return d.fine[int(v*((outSteps-1)/fineTop)+0.5)]
	}
	return d.out[int(v*(outSteps-1)+0.5)]
}

var (
	destMu sync.Mutex
	dests  = map[Space]*destination{}
)

// destinationOf parses a built-in profile and makes its output table, once.
func destinationOf(space Space) (*destination, error) {
	destMu.Lock()
	defer destMu.Unlock()
	if d, ok := dests[space]; ok {
		return d, nil
	}
	b := Builtin(space, false)
	if b == nil {
		return nil, fmt.Errorf("icc: %q is not a color space built in; it is srgb, adobergb, rommrgb or displayp3", space)
	}
	p, err := Parse(b)
	if err != nil {
		return nil, err
	}
	d := &destination{profile: p, inverse: inv3(p.Matrix), out: make([]uint8, outSteps), fine: make([]uint8, outSteps)}
	d.whiteY = p.Matrix[1][0] + p.Matrix[1][1] + p.Matrix[1][2]
	// The three curves of a built-in space are one.
	curve := &p.TRC[0]
	for i := range d.out {
		d.out[i] = uint8(math.Round(curve.Inverse(float64(i)/(outSteps-1)) * 255))
		d.fine[i] = uint8(math.Round(curve.Inverse(float64(i)/(outSteps-1)*fineTop) * 255))
	}
	dests[space] = d
	return d, nil
}

// Transform converts 8-bit samples from a source profile into a built-in
// space, relative colorimetric, clipping what falls outside its gamut.
// A color picture goes through the source's tone curves, one table a
// channel, a 3x3 matrix to the destination's linear RGB, and the
// destination's output table; or, from a profile of lookup tables, through
// its device to PCS table, pixel by pixel, and the destination's matrix and
// output table. A grayscale one goes through one table of 256 entries. An
// abstract profile between source and destination, and a device link
// after the destination, are evaluated pixel by pixel. It is safe for
// concurrent use.
type Transform struct {
	gray     bool
	grayLUT  [256]uint8
	in       [3][256]float32
	m        [3][3]float32
	tables   *Profile // a source converted through its tables
	dst      *destination
	identity bool
	// abstract is an abstract profile the PCS colors of tables go through.
	abstract *Link
	// link is a device link the destination's values go through.
	link *Link
}

// NewTransform makes the transform from src into dst for a grayscale
// picture (gray) or a color one. A color picture takes an RGB profile; a
// grayscale picture takes a gray profile, or an RGB one, of which the
// lightness of equal red, green and blue is used (PS3.3 C.11.15.1.1 has
// the profile RGB whatever the image's Photometric Interpretation).
func NewTransform(src *Profile, dst Space, gray bool) (*Transform, error) {
	return NewTransformThrough(src, nil, dst, gray)
}

// NewTransformThrough is NewTransform with the abstract profile abstract,
// when it is not nil, applied to the PCS colors between src and dst, as a
// transform of three profiles is made (ICC.1 8.9). Of a grayscale
// picture's colors the luminance after it is kept.
func NewTransformThrough(src *Profile, abstract *Link, dst Space, gray bool) (*Transform, error) {
	d, err := destinationOf(dst)
	if err != nil {
		return nil, err
	}
	if abstract != nil && !abstract.Abstract {
		return nil, unsupported("a device link where an abstract profile goes")
	}
	t := &Transform{gray: gray, dst: d}
	pcs := func(v [3]float64) [3]float64 {
		xyz := src.ToXYZ(v)
		if abstract != nil {
			xyz = abstract.XYZ(xyz)
		}
		return xyz
	}
	if gray {
		for v := range 256 {
			x := float64(v) / 255
			// The luminance of the gray, or of equal red, green and blue.
			y := pcs([3]float64{x, x, x})[1]
			t.grayLUT[v] = d.encode(float32(y / d.whiteY))
		}
		t.identity = true
		for v := range 256 {
			t.identity = t.identity && t.grayLUT[v] == uint8(v)
		}
		return t, nil
	}
	if src.Gray {
		return nil, unsupported("a gray profile for a color picture")
	}
	if src.toPCS != nil || abstract != nil {
		t.tables, t.abstract = src, abstract
		for i := range 3 {
			for j := range 3 {
				t.m[i][j] = float32(d.inverse[i][j])
			}
		}
		return t, nil
	}
	for c := range 3 {
		for v := range 256 {
			t.in[c][v] = float32(src.TRC[c].Eval(float64(v) / 255))
		}
	}
	m := mul3(d.inverse, src.Matrix)
	t.identity = true
	for i := range 3 {
		for j := range 3 {
			// Colorants are held to 1/65536 (s15Fixed16Number), so a
			// primary two spaces share, sRGB's red in Adobe RGB, comes out
			// a few millionths of another, which a gamma curve raises to
			// two levels above black. What small comes of rounding is 0.
			if math.Abs(m[i][j]) < 1e-4 {
				m[i][j] = 0
			}
			t.m[i][j] = float32(m[i][j])
			want := 0.0
			if i == j {
				want = 1
			}
			if math.Abs(m[i][j]-want) > 2e-4 {
				t.identity = false
			}
		}
	}
	// The source is the destination when every sample comes back as it was.
	for c := range 3 {
		for v := 0; v < 256 && t.identity; v++ {
			var px [3]byte
			px[c] = byte(v)
			got := px
			t.rgb(got[:])
			t.identity = got == px
		}
	}
	return t, nil
}

// Identity reports that the transform leaves every sample as it is, to
// within the rounding of 8 bits: for a grayscale picture every level
// comes back as it was, and for a color one the matrix is all but the
// identity and each channel alone comes back as it was. A transform with a
// device link is not the identity.
func (t *Transform) Identity() bool { return t.identity && t.link == nil }

// Followed is t followed by the device link link, for a grayscale picture
// (gray) or a color one, whose kind the link's must be; nil t is the
// device link alone.
func Followed(t *Transform, link *Link, gray bool) (*Transform, error) {
	switch {
	case link.Abstract:
		return nil, unsupported("an abstract profile where a device link goes")
	case link.Gray != gray && gray:
		return nil, unsupported("a device link of RGB for a grayscale picture")
	case link.Gray != gray:
		return nil, unsupported("a device link of gray for a color picture")
	}
	var out Transform
	if t != nil {
		out = *t
	} else {
		out = Transform{gray: gray, identity: true}
		for v := range 256 {
			out.grayLUT[v] = uint8(v)
		}
	}
	out.link = link
	if gray {
		// The link folds into the one table.
		for v := range 256 {
			out.grayLUT[v] = uint8(math.Round(link.Device([3]float64{float64(out.grayLUT[v]) / 255})[0] * 255))
		}
	}
	return &out, nil
}

// Gray converts one grayscale sample.
func (t *Transform) Gray(v uint8) uint8 { return t.grayLUT[v] }

// RGB converts one pixel, its red, green and blue in p[0:3], in place.
func (t *Transform) RGB(p []byte) {
	// One test and one call, so that RGB is inlined into a caller's loop
	// over pixels.
	if t.identity && t.link == nil {
		return
	}
	t.convert(p)
}

// convert converts a pixel through the transform. Tone curves and a
// matrix, the common case, are table lookups done here; a profile of lookup
// tables, an abstract profile and a device link are evaluated for the pixel.
func (t *Transform) convert(p []byte) {
	if t.tables == nil && t.link == nil {
		r, g, b := t.in[0][p[0]], t.in[1][p[1]], t.in[2][p[2]]
		for c := range 3 {
			// Clipped to the destination's gamut.
			p[c] = t.dst.encode(t.m[c][0]*r + t.m[c][1]*g + t.m[c][2]*b)
		}
		return
	}
	if !t.identity {
		t.rgb(p)
	}
	if t.link != nil {
		v := t.link.Device([3]float64{float64(p[0]) / 255, float64(p[1]) / 255, float64(p[2]) / 255})
		for c := range 3 {
			p[c] = uint8(math.Round(v[c] * 255))
		}
	}
}

// rgb converts a pixel from the source into the destination, the device
// link left out.
func (t *Transform) rgb(p []byte) {
	if t.tables == nil {
		t.matrix(p, t.in[0][p[0]], t.in[1][p[1]], t.in[2][p[2]])
		return
	}
	xyz := t.tables.ToXYZ([3]float64{float64(p[0]) / 255, float64(p[1]) / 255, float64(p[2]) / 255})
	if t.abstract != nil {
		xyz = t.abstract.XYZ(xyz)
	}
	t.matrix(p, float32(xyz[0]), float32(xyz[1]), float32(xyz[2]))
}

// matrix puts linear r, g and b, or PCS XYZ, through the 3x3 matrix to the
// destination's linear RGB and its output table, into p.
func (t *Transform) matrix(p []byte, r, g, b float32) {
	for c := range 3 {
		// Clipped to the destination's gamut.
		p[c] = t.dst.encode(t.m[c][0]*r + t.m[c][1]*g + t.m[c][2]*b)
	}
}
