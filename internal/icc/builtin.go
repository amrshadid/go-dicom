package icc

import (
	"bytes"
	"encoding/binary"
	"math"
	"sync"
)

// Space is one of the color spaces built in, by the name PS3.18 8.3.5.1.5
// gives its iccprofile value.
type Space string

// The color spaces built in, all display profiles of three colorants
// adapted to the D50 of the profile connection space by the Bradford
// transform, as the ICC's own profiles of them are made.
const (
	// SRGB is IEC 61966-2-1: the ITU-R BT.709 primaries, D65, and the sRGB
	// tone curve.
	SRGB Space = "srgb"
	// AdobeRGB is Adobe RGB (1998): D65 and a gamma of 563/256.
	AdobeRGB Space = "adobergb"
	// ROMMRGB is ISO 22028-2 ROMM RGB (ProPhoto): D50 and a gamma of 1.8.
	ROMMRGB Space = "rommrgb"
	// DisplayP3 is the DCI-P3 primaries with D65 and the sRGB tone curve.
	DisplayP3 Space = "displayp3"
)

// Spaces are the color spaces built in.
var Spaces = []Space{SRGB, AdobeRGB, ROMMRGB, DisplayP3}

// spaceDef is how a built-in space is made.
type spaceDef struct {
	desc      string
	primaries [3][2]float64 // x, y of red, green and blue
	white     [2]float64
	curve     []byte // the curv tag data
}

// D50 is the PCS illuminant and white, XYZ, as ICC.1 7.2.16 gives it.
var D50 = [3]float64{0.9642, 1.0, 0.8249}

var (
	srgbCurve = srgbTable()
	defs      = map[Space]spaceDef{
		SRGB: {"sRGB IEC61966-2.1", [3][2]float64{{0.64, 0.33}, {0.30, 0.60}, {0.15, 0.06}},
			[2]float64{0.3127, 0.3290}, srgbCurve},
		AdobeRGB: {"Adobe RGB (1998) compatible", [3][2]float64{{0.64, 0.33}, {0.21, 0.71}, {0.15, 0.06}},
			[2]float64{0.3127, 0.3290}, gammaCurve(0x0233)},
		ROMMRGB: {"ROMM RGB (ProPhoto) compatible", [3][2]float64{{0.7347, 0.2653}, {0.1596, 0.8404}, {0.0366, 0.0001}},
			[2]float64{0.3457, 0.3585}, gammaCurve(0x01CD)},
		DisplayP3: {"Display P3", [3][2]float64{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}},
			[2]float64{0.3127, 0.3290}, srgbCurve},
	}
)

// gammaCurve is a curv tag of one entry, a gamma in u8Fixed8Number.
func gammaCurve(g uint16) []byte {
	b := []byte("curv\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00")
	binary.BigEndian.PutUint16(b[12:], g)
	return b
}

// srgbTable is the sRGB tone curve (IEC 61966-2-1) as a curv tag of 1024
// entries, as the version 2 sRGB profiles have it: version 2 has no
// parametric curve.
func srgbTable() []byte {
	const n = 1024
	var b bytes.Buffer
	b.WriteString("curv\x00\x00\x00\x00")
	_ = binary.Write(&b, binary.BigEndian, uint32(n))
	for i := range n {
		x := float64(i) / (n - 1)
		var y float64
		if x <= 0.04045 {
			y = x / 12.92
		} else {
			y = math.Pow((x+0.055)/1.055, 2.4)
		}
		_ = binary.Write(&b, binary.BigEndian, uint16(math.Round(y*65535)))
	}
	return b.Bytes()
}

// bradford is the Bradford cone response matrix.
var bradford = [3][3]float64{
	{0.8951, 0.2664, -0.1614},
	{-0.7502, 1.7135, 0.0367},
	{0.0389, -0.0685, 1.0296},
}

// adaptation is the Bradford transform from white to D50.
func adaptation(white [3]float64) [3][3]float64 {
	var src, dst [3]float64
	for i := range 3 {
		for k := range 3 {
			src[i] += bradford[i][k] * white[k]
			dst[i] += bradford[i][k] * D50[k]
		}
	}
	var scale [3][3]float64
	for i := range 3 {
		scale[i][i] = dst[i] / src[i]
	}
	return mul3(inv3(bradford), mul3(scale, bradford))
}

// colorants returns the D50 colorant matrix of a space, its columns red,
// green and blue, and its chromatic adaptation.
func colorants(def spaceDef) (m, chad [3][3]float64) {
	p, white := primariesXYZ(def.primaries, def.white)
	chad = adaptation(white)
	return mul3(chad, p), chad
}

// primariesXYZ returns the matrix from linear RGB of the primaries to XYZ
// under their own white, its columns red, green and blue, and that white's
// XYZ.
func primariesXYZ(primaries [3][2]float64, whiteXY [2]float64) (p [3][3]float64, white [3]float64) {
	xyz := func(x, y float64) [3]float64 { return [3]float64{x / y, 1, (1 - x - y) / y} }
	white = xyz(whiteXY[0], whiteXY[1])
	for c := range 3 {
		v := xyz(primaries[c][0], primaries[c][1])
		for row := range 3 {
			p[row][c] = v[row]
		}
	}
	// Scale each primary so that the three add up to the white.
	s := inv3(p)
	var k [3]float64
	for i := range 3 {
		for j := range 3 {
			k[i] += s[i][j] * white[j]
		}
	}
	for row := range 3 {
		for c := range 3 {
			p[row][c] *= k[c]
		}
	}
	return p, white
}

// XYZ returns the matrix from linear RGB of the given primaries (the CIE
// xy of red, green and blue) to XYZ under their white point (CIE xy). Its
// middle row is the luminance of each primary.
func XYZ(primaries [3][2]float64, white [2]float64) [3][3]float64 {
	p, _ := primariesXYZ(primaries, white)
	return p
}

// XYZD50 is XYZ adapted to D50 by the Bradford transform: the colorant
// matrix an ICC profile of those primaries holds (Profile.Matrix).
func XYZD50(primaries [3][2]float64, white [2]float64) [3][3]float64 {
	m, _ := colorants(spaceDef{primaries: primaries, white: white})
	return m
}

// XYZUnder is XYZ adapted by the Bradford transform to the white to (CIE
// xy): the light of linear RGB of the primaries as seen under that white.
// Its middle row is each primary's luminance there.
func XYZUnder(primaries [3][2]float64, white, to [2]float64) [3][3]float64 {
	_, target := primariesXYZ(primaries, to)
	return mul3(inv3(adaptation(target)), XYZD50(primaries, white))
}

// Between returns the matrix that takes linear RGB of the space whose D50
// colorant matrix is src into linear RGB of the one whose matrix is dst,
// through XYZ, as a matrix profile to matrix profile transform does.
func Between(src, dst [3][3]float64) [3][3]float64 {
	return mul3(inv3(dst), src)
}

// builtKey names a built profile.
type builtKey struct {
	space Space
	gray  bool
}

var (
	builtMu sync.Mutex
	built   = map[builtKey][]byte{}
)

// Builtin returns the ICC profile of a built-in space: an RGB display
// profile, or with gray a gray one of the same tone curve, the profile to
// embed in a grayscale picture in that space. It returns nil for a name
// that is not one. The bytes are shared; do not change them.
func Builtin(space Space, gray bool) []byte {
	def, ok := defs[space]
	if !ok {
		return nil
	}
	builtMu.Lock()
	defer builtMu.Unlock()
	key := builtKey{space, gray}
	if b, ok := built[key]; ok {
		return b
	}
	b := buildProfile(def, gray)
	built[key] = b
	return b
}

// Fixed is v as an s15Fixed16Number, the ICC's fixed point number.
func Fixed(v float64) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, uint32(int32(math.Round(v*65536))))
	return b
}

// XYZTag is an XYZType tag of one value.
func XYZTag(v [3]float64) []byte {
	out := []byte("XYZ \x00\x00\x00\x00")
	for _, c := range v {
		out = append(out, Fixed(c)...)
	}
	return out
}

// ParaTag is a parametricCurveType of function type fn and its parameters
// (ICC.1 10.18).
func ParaTag(fn uint16, params ...float64) []byte {
	b := []byte("para\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.BigEndian.PutUint16(b[8:], fn)
	for _, p := range params {
		b = append(b, Fixed(p)...)
	}
	return b
}

// Tag is a tag of a profile Assemble lays out: its signature and its data.
type Tag struct {
	Sig  string
	Data []byte
}

// Assemble lays out a profile by ICC.1 7: a 128-byte header of version
// (0x02100000 for 2.1), class, data color space and PCS, relative
// colorimetric, its illuminant D50; the tag table; and the tags at offsets
// a multiple of four, a tag of the same bytes as one before it sharing
// that one's.
func Assemble(version uint32, class, space, pcs string, tags []Tag) []byte {
	offset := 128 + 4 + 12*len(tags)
	var table, data bytes.Buffer
	_ = binary.Write(&table, binary.BigEndian, uint32(len(tags)))
	for i, t := range tags {
		for (offset+data.Len())%4 != 0 {
			data.WriteByte(0)
		}
		at := -1
		for j := range i {
			if bytes.Equal(tags[j].Data, t.Data) {
				at = int(binary.BigEndian.Uint32(table.Bytes()[4+12*j+4:]))
				break
			}
		}
		if at < 0 {
			at = offset + data.Len()
			data.Write(t.Data)
		}
		table.WriteString(t.Sig)
		_ = binary.Write(&table, binary.BigEndian, uint32(at))
		_ = binary.Write(&table, binary.BigEndian, uint32(len(t.Data)))
	}
	for data.Len()%4 != 0 {
		data.WriteByte(0)
	}

	header := make([]byte, 128)
	size := 128 + table.Len() + data.Len()
	binary.BigEndian.PutUint32(header[0:], uint32(size))
	binary.BigEndian.PutUint32(header[8:], version)
	copy(header[12:], class)
	copy(header[16:], space)
	copy(header[20:], pcs)
	binary.BigEndian.PutUint16(header[24:], 2026)
	binary.BigEndian.PutUint16(header[26:], 1)
	binary.BigEndian.PutUint16(header[28:], 1)
	copy(header[36:], "acsp")
	binary.BigEndian.PutUint32(header[64:], 1) // relative colorimetric
	copy(header[68:], Fixed(D50[0]))
	copy(header[72:], Fixed(D50[1]))
	copy(header[76:], Fixed(D50[2]))
	return append(append(header, table.Bytes()...), data.Bytes()...)
}

// buildProfile lays out a version 2.1 display profile by ICC.1:2001-04, the
// three tone curves sharing one.
func buildProfile(def spaceDef, gray bool) []byte {
	xyz := XYZTag
	desc := func(text string) []byte {
		var b bytes.Buffer
		b.WriteString("desc\x00\x00\x00\x00")
		_ = binary.Write(&b, binary.BigEndian, uint32(len(text)+1))
		b.WriteString(text)
		b.WriteByte(0)
		b.Write(make([]byte, 4+4+2+1+67)) // no Unicode, no ScriptCode
		return b.Bytes()
	}
	m, chad := colorants(def)
	sf32 := []byte("sf32\x00\x00\x00\x00")
	for i := range 9 {
		sf32 = append(sf32, Fixed(chad[i/3][i%3])...)
	}
	type tagData = Tag
	name := def.desc
	if gray {
		name += " gray"
	}
	tags := []tagData{
		{"desc", desc(name)},
		{"cprt", append([]byte("text\x00\x00\x00\x00"), "No copyright, use freely\x00"...)},
		{"wtpt", xyz(D50)},
	}
	if gray {
		tags = append(tags, tagData{"kTRC", def.curve})
	} else {
		tags = append(tags,
			tagData{"chad", sf32},
			tagData{"rXYZ", xyz([3]float64{m[0][0], m[1][0], m[2][0]})},
			tagData{"gXYZ", xyz([3]float64{m[0][1], m[1][1], m[2][1]})},
			tagData{"bXYZ", xyz([3]float64{m[0][2], m[1][2], m[2][2]})},
			tagData{"rTRC", def.curve}, tagData{"gTRC", def.curve}, tagData{"bTRC", def.curve})
	}

	space := "RGB "
	if gray {
		space = "GRAY"
	}
	return Assemble(0x02100000, "mntr", space, "XYZ ", tags)
}
