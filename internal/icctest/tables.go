package icctest

// Profiles of lookup tables: one of each tag type (lut8Type, lut16Type,
// lutAtoBType and lutBtoAType), RGB and gray, with XYZ and CIELAB as
// connection space. The RGB ones model the same device, Display P3's
// primaries under a gamma of 2.2, so what a profile gives can be checked
// against the matrix profile of that device as well as against another
// color management engine.

import (
	"encoding/binary"
	"math"

	"github.com/amrshadid/go-dicom/internal/icc"
)

// Gamma is the device's tone curve, a pure power.
const Gamma = 2.2

// Colorants is the device's D50 colorant matrix, its columns red, green and
// blue: Display P3 adapted to D50 by Bradford.
var Colorants = icc.XYZD50([3][2]float64{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}}, [2]float64{0.3127, 0.3290})

// Matrix is the matrix profile of the device, the reference the table
// profiles model.
func Matrix() []byte {
	m := Colorants
	curve := icc.ParaTag(0, Gamma)
	return icc.Assemble(0x04300000, "mntr", "RGB ", "XYZ ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "rXYZ", Data: icc.XYZTag([3]float64{m[0][0], m[1][0], m[2][0]})},
		{Sig: "gXYZ", Data: icc.XYZTag([3]float64{m[0][1], m[1][1], m[2][1]})},
		{Sig: "bXYZ", Data: icc.XYZTag([3]float64{m[0][2], m[1][2], m[2][2]})},
		{Sig: "rTRC", Data: curve}, {Sig: "gTRC", Data: curve}, {Sig: "bTRC", Data: curve},
	})
}

// Lut16Lab is a version 2 RGB display profile of CIELAB connection space
// whose tables are lut16Type: device to PCS through a 9-point grid to legacy
// 16-bit Lab; PCS to device through a 17-point grid to device values. The
// input and output tables are the identity. Both intents' tags are the
// same.
func Lut16Lab() []byte {
	ident := func(c int, x float64) float64 { return x }
	toPCS := lut16(3, 3, 9, 2, 2, ident,
		func(in []float64) []float64 {
			lin := []float64{math.Pow(in[0], Gamma), math.Pow(in[1], Gamma), math.Pow(in[2], Gamma)}
			return labLegacy(icc.XYZToLab(xyzOf(lin)))
		}, ident)
	fromPCS := lut16(3, 3, 17, 2, 2, ident,
		func(in []float64) []float64 {
			lab := [3]float64{in[0] * 65535 / 65280 * 100, in[1]*65535/256 - 128, in[2]*65535/256 - 128}
			lin := linearOf(icc.LabToXYZ(lab))
			return []float64{math.Pow(lin[0], 1/Gamma), math.Pow(lin[1], 1/Gamma), math.Pow(lin[2], 1/Gamma)}
		}, ident)
	return icc.Assemble(0x02100000, "mntr", "RGB ", "Lab ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "A2B0", Data: toPCS}, {Sig: "A2B1", Data: toPCS},
		{Sig: "B2A0", Data: fromPCS}, {Sig: "B2A1", Data: fromPCS},
	})
}

// Lut8XYZ is a version 2 RGB display profile of XYZ connection space whose
// tables are lut8Type: device to PCS through input tables of the gamma and
// a 9-point grid to XYZ; PCS to device through the lut8Type's matrix, to
// linear RGB of XYZ in its encoding, a grid of the identity and output
// tables of the inverse gamma.
func Lut8XYZ() []byte {
	toPCS := lut8(nil, 3, 9,
		func(c int, x float64) float64 { return math.Pow(x, Gamma) },
		func(in []float64) []float64 {
			xyz := xyzOf(in)
			return []float64{xyz[0] * 32768 / 65535, xyz[1] * 32768 / 65535, xyz[2] * 32768 / 65535}
		},
		func(c int, x float64) float64 { return x })
	inv := inverse(Colorants)
	for i := range inv {
		for j := range inv[i] {
			inv[i][j] *= 65535.0 / 32768
		}
	}
	fromPCS := lut8(&inv, 3, 9,
		func(c int, x float64) float64 { return x },
		func(in []float64) []float64 { return in },
		func(c int, x float64) float64 { return math.Pow(x, 1/Gamma) })
	return icc.Assemble(0x02100000, "mntr", "RGB ", "XYZ ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "A2B0", Data: toPCS}, {Sig: "B2A0", Data: fromPCS},
	})
}

// ModularXYZ is a version 4 RGB display profile of XYZ connection space
// whose tables are lutAtoBType and lutBtoAType: device to PCS through M
// curves of the gamma, the colorants as the matrix and B curves of the
// identity; PCS to device through B curves of the identity, the inverse
// matrix, M curves of the inverse gamma, a 5-point grid that pulls each
// channel a tenth of the way to their mean, and A curves of the identity.
func ModularXYZ() []byte {
	k := 32768.0 / 65535
	var m [3][3]float64
	for i := range 3 {
		for j := range 3 {
			m[i][j] = Colorants[i][j] * k
		}
	}
	inv := inverse(m)
	ident, gamma, ungamma := icc.ParaTag(0, 1), icc.ParaTag(0, Gamma), icc.ParaTag(0, 1/Gamma)
	toPCS := modular("mAB ", 3, 3, [][]byte{ident, ident, ident}, &m, [][]byte{gamma, gamma, gamma}, nil, nil)
	grid := clut8(3, 3, 5, func(in []float64) []float64 {
		mean := (in[0] + in[1] + in[2]) / 3
		return []float64{0.9*in[0] + 0.1*mean, 0.9*in[1] + 0.1*mean, 0.9*in[2] + 0.1*mean}
	})
	fromPCS := modular("mBA ", 3, 3, [][]byte{ident, ident, ident}, &inv, [][]byte{ungamma, ungamma, ungamma}, grid, [][]byte{ident, ident, ident})
	return icc.Assemble(0x04300000, "mntr", "RGB ", "XYZ ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "A2B0", Data: toPCS}, {Sig: "B2A0", Data: fromPCS},
	})
}

// GrayLab is a version 4 gray output (printer) profile of CIELAB connection
// space, its gray encoded by the sRGB transfer function, whose tables are
// lutAtoBType and lutBtoAType: device to PCS through an A curve of the
// identity and a 17-point grid to L*, a* and b* of 0; PCS to device through
// a 17-point grid over L*a*b* and an A curve of the identity. (A pure power
// is too steep near black for two decoders of the same image to agree
// within a level there.)
func GrayLab() []byte {
	ident := icc.ParaTag(0, 1)
	b := [][]byte{ident, ident, ident}
	toGrid := clut8(1, 3, 17, func(in []float64) []float64 {
		y := SRGBDecode(in[0])
		lab := icc.XYZToLab([3]float64{y * icc.D50[0], y, y * icc.D50[2]})
		return []float64{lab[0] / 100, 128.0 / 255, 128.0 / 255}
	})
	toPCS := modular("mAB ", 1, 3, b, nil, nil, toGrid, [][]byte{ident})
	fromGrid := clut8(3, 1, 17, func(in []float64) []float64 {
		return []float64{srgbEncode(icc.LabToXYZ([3]float64{in[0] * 100, 0, 0})[1])}
	})
	fromPCS := modular("mBA ", 3, 1, b, nil, nil, fromGrid, [][]byte{ident})
	return icc.Assemble(0x04300000, "prtr", "GRAY", "Lab ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "A2B0", Data: toPCS}, {Sig: "B2A0", Data: fromPCS},
	})
}

// SRGBDecode is the sRGB transfer function, from the encoded value to
// linear light (IEC 61966-2-1).
func SRGBDecode(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func srgbEncode(y float64) float64 {
	if y <= 0.0031308 {
		return 12.92 * y
	}
	return 1.055*math.Pow(y, 1/2.4) - 0.055
}

// xyzOf is the XYZ of linear device RGB.
func xyzOf(lin []float64) [3]float64 {
	var out [3]float64
	for i := range 3 {
		for j := range 3 {
			out[i] += Colorants[i][j] * lin[j]
		}
	}
	return out
}

// linearOf is the linear device RGB of XYZ, clipped to 0 to 1.
func linearOf(xyz [3]float64) []float64 {
	inv := inverse(Colorants)
	out := make([]float64, 3)
	for i := range 3 {
		for j := range 3 {
			out[i] += inv[i][j] * xyz[j]
		}
		out[i] = math.Min(math.Max(out[i], 0), 1)
	}
	return out
}

// labLegacy is the lut16Type encoding of L*a*b*, 0 to 1.
func labLegacy(lab [3]float64) []float64 {
	return []float64{lab[0] / 100 * 65280 / 65535, (lab[1] + 128) * 256 / 65535, (lab[2] + 128) * 256 / 65535}
}

// inverse is the inverse of m: from the identity into m.
func inverse(m [3][3]float64) [3][3]float64 {
	return icc.Between([3][3]float64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}, m)
}

// gridPoints visits every point of a grid of n points along each of in
// inputs, the first input varying slowest, with its coordinates 0 to 1.
func gridPoints(in, n int, visit func(x []float64)) {
	total := 1
	for range in {
		total *= n
	}
	x := make([]float64, in)
	for k := range total {
		r := k
		for d := in - 1; d >= 0; d-- {
			x[d] = float64(r%n) / float64(n-1)
			r /= n
		}
		visit(x)
	}
}

func clip(v float64) float64 { return math.Min(math.Max(v, 0), 1) }

func put16(b []byte, v float64) []byte {
	return binary.BigEndian.AppendUint16(b, uint16(math.Round(clip(v)*65535)))
}

// matrixBytes is m as nine s15Fixed16Numbers by rows, or the identity.
func matrixBytes(m *[3][3]float64) []byte {
	var b []byte
	for i := range 9 {
		v := float64(0)
		if m != nil {
			v = m[i/3][i%3]
		} else if i%4 == 0 {
			v = 1
		}
		b = append(b, icc.Fixed(v)...)
	}
	return b
}

// lut16 is a lut16Type of in inputs and out outputs, a grid of n points,
// input tables of inN entries and output tables of outN.
func lut16(in, out, n, inN, outN int, inCurve func(int, float64) float64, grid func([]float64) []float64, outCurve func(int, float64) float64) []byte {
	b := []byte("mft2\x00\x00\x00\x00")
	b = append(b, byte(in), byte(out), byte(n), 0)
	b = append(b, matrixBytes(nil)...)
	b = binary.BigEndian.AppendUint16(b, uint16(inN))
	b = binary.BigEndian.AppendUint16(b, uint16(outN))
	for c := range in {
		for k := range inN {
			b = put16(b, inCurve(c, float64(k)/float64(inN-1)))
		}
	}
	gridPoints(in, n, func(x []float64) {
		for _, v := range grid(x) {
			b = put16(b, v)
		}
	})
	for c := range out {
		for k := range outN {
			b = put16(b, outCurve(c, float64(k)/float64(outN-1)))
		}
	}
	return b
}

// lut8 is a lut8Type of in inputs and out outputs and a grid of n points,
// with the matrix m (the identity when nil).
func lut8(m *[3][3]float64, in, n int, inCurve func(int, float64) float64, grid func([]float64) []float64, outCurve func(int, float64) float64) []byte {
	out := in
	b := []byte("mft1\x00\x00\x00\x00")
	b = append(b, byte(in), byte(out), byte(n), 0)
	b = append(b, matrixBytes(m)...)
	put8 := func(v float64) { b = append(b, byte(math.Round(clip(v)*255))) }
	for c := range in {
		for k := range 256 {
			put8(inCurve(c, float64(k)/255))
		}
	}
	gridPoints(in, n, func(x []float64) {
		for _, v := range grid(x) {
			put8(v)
		}
	})
	for c := range out {
		for k := range 256 {
			put8(outCurve(c, float64(k)/255))
		}
	}
	return b
}

// clut8 is the CLUT of a lutAtoBType or lutBtoAType: a grid of n points
// along each of in inputs, out values of two bytes at each.
func clut8(in, out, n int, grid func([]float64) []float64) []byte {
	b := make([]byte, 20)
	for d := range in {
		b[d] = byte(n)
	}
	b[16] = 2
	gridPoints(in, n, func(x []float64) {
		vs := grid(x)
		for _, v := range vs[:out] {
			b = put16(b, v)
		}
	})
	return b
}

// modular is a lutAtoBType ("mAB ") or lutBtoAType ("mBA ") of in inputs
// and out outputs: its B curves, matrix (nil for none), M curves, CLUT and
// A curves, each but the B curves absent when nil.
func modular(sig string, in, out int, bCurves [][]byte, m *[3][3]float64, mCurves [][]byte, clut []byte, aCurves [][]byte) []byte {
	b := []byte(sig + "\x00\x00\x00\x00")
	b = append(b, byte(in), byte(out), 0, 0)
	b = append(b, make([]byte, 20)...) // the five offsets
	pad := func() {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	at := func(k int) { binary.BigEndian.PutUint32(b[12+4*k:], uint32(len(b))) }
	curves := func(k int, cs [][]byte) {
		if cs == nil {
			return
		}
		at(k)
		for _, c := range cs {
			b = append(b, c...)
			pad()
		}
	}
	curves(0, bCurves)
	if m != nil {
		at(1)
		b = append(b, matrixBytes(m)...)
		b = append(b, make([]byte, 12)...) // no offset
	}
	curves(2, mCurves)
	if clut != nil {
		at(3)
		b = append(b, clut...)
		pad()
	}
	curves(4, aCurves)
	return b
}
