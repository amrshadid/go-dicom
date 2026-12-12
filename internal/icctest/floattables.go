package icctest

// Profiles of floating point tables (ICC.1:2022 10.15, multiProcessElementsType
// in the D2Bx and B2Dx tags), RGB and gray, with XYZ and CIELAB as
// connection space, of the same device as the other table profiles. Their
// elements use every kind there is: curve sets of segmented curves with each
// formula and a sampled segment, matrices with and without offsets and of
// other shapes than 3 by 3, and tables of one and three inputs.

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/amrshadid/go-dicom/internal/icc"
)

// FloatXYZ is a version 4 RGB display profile of XYZ connection space whose
// tables are floating point. Device to PCS: a curve set of the gamma (a
// sampled segment up to 0.25, a power above) and the colorant matrix. PCS to
// device: the inverse matrix, a curve set of the inverse gamma, a 9-point
// table pulling the channels 10% toward their mean, and two curve sets
// that undo each other, one a logarithm and the other an exponential.
// Both intents' tags are the same.
func FloatXYZ() []byte {
	toPCS := mpet(3, 3, gammaCurves(), matf(3, 3, Colorants[:], nil))
	inv := inverse(Colorants)
	ident := curf(parf(0, 1, 1, 0, 0))
	logC := curf(parf(1, 1, 1, 9, 1, 0))           // log10(9x + 1)
	expC := curf(parf(2, 1.0/9, 10, 1, 0, -1.0/9)) // (10^x - 1) / 9
	invGamma := curf(parf(0, 1, 1, 0, 0), parf(0, 1/Gamma, 1, 0, 0), 0)
	fromPCS := mpet(3, 3,
		matf(3, 3, inv[:], nil),
		cvst(invGamma, invGamma, invGamma),
		clutf(3, 3, 9, func(x []float64) []float64 {
			mean := (x[0] + x[1] + x[2]) / 3
			return []float64{x[0] + 0.1*(mean-x[0]), x[1] + 0.1*(mean-x[1]), x[2] + 0.1*(mean-x[2])}
		}),
		cvst(ident, logC, expC),
		cvst(ident, expC, logC),
	)
	return icc.Assemble(0x04300000, "mntr", "RGB ", "XYZ ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "D2B0", Data: toPCS}, {Sig: "D2B1", Data: toPCS},
		{Sig: "B2D0", Data: fromPCS}, {Sig: "B2D1", Data: fromPCS},
	})
}

// FloatLab is a version 4 RGB input profile of CIELAB connection space whose
// tables are floating point, each the CIE formulas exactly. Device to PCS:
// the gamma, the colorant matrix, a matrix dividing by the white, a curve
// set of f(t) (two formula segments, one with an offset), and a matrix with
// offsets to L*, a* and b*. PCS to device: those steps' inverses, then a
// 5-point table of the identity.
func FloatLab() []byte {
	const e, k = 216.0 / 24389, 24389.0 / 27
	w := icc.D50
	f := curf(parf(0, 1, k/116, 16.0/116, 0), parf(0, 1.0/3, 1, 0, 0), e)
	toLab := [3][3]float64{{0, 116, 0}, {500, -500, 0}, {0, 200, -200}}
	toPCS := mpet(3, 3, gammaCurves(), matf(3, 3, Colorants[:], nil),
		matf(3, 3, [][3]float64{{1 / w[0], 0, 0}, {0, 1, 0}, {0, 0, 1 / w[2]}}, nil),
		cvst(f, f, f),
		matf(3, 3, toLab[:], []float64{-16, 0, 0}))
	// From L*a*b* to f(X), f(Y) and f(Z), then to X, Y and Z.
	fromLab := [3][3]float64{{1.0 / 116, 1.0 / 500, 0}, {1.0 / 116, 0, 0}, {1.0 / 116, 0, -1.0 / 200}}
	finv := curf(parf(0, 1, 116/k, -16/k, 0), parf(0, 3, 1, 0, 0), math.Cbrt(e))
	inv := inverse(Colorants)
	invGamma := curf(parf(0, 1, 1, 0, 0), parf(0, 1/Gamma, 1, 0, 0), 0)
	fromPCS := mpet(3, 3,
		matf(3, 3, fromLab[:], []float64{16.0 / 116, 16.0 / 116, 16.0 / 116}),
		cvst(finv, finv, finv),
		matf(3, 3, [][3]float64{{w[0], 0, 0}, {0, 1, 0}, {0, 0, w[2]}}, nil),
		matf(3, 3, inv[:], nil),
		cvst(invGamma, invGamma, invGamma),
		clutf(3, 3, 5, func(x []float64) []float64 { return append([]float64(nil), x...) }))
	return icc.Assemble(0x04300000, "scnr", "RGB ", "Lab ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "D2B0", Data: toPCS}, {Sig: "D2B1", Data: toPCS},
		{Sig: "B2D0", Data: fromPCS}, {Sig: "B2D1", Data: fromPCS},
	})
}

// FloatGrayLab is a version 4 gray output profile of CIELAB connection space
// whose tables are floating point, its gray encoded by the sRGB transfer
// function. Device to PCS: a curve set of the sRGB decoding (two formula
// segments) and a 64-point table of one input to L*, a* and b* of 0. PCS to
// device: a matrix of three inputs and one output taking L* to 0 to 1, and
// a 255-point table of one input to the gray.
func FloatGrayLab() []byte {
	decode := curf(parf(0, 1, 1.0/12.92, 0, 0), parf(0, 2.4, 1/1.055, 0.055/1.055, 0), 0.04045)
	toPCS := mpet(1, 3, cvst(decode), clutf(1, 3, 64, func(x []float64) []float64 {
		lab := icc.XYZToLab([3]float64{x[0] * icc.D50[0], x[0], x[0] * icc.D50[2]})
		return []float64{lab[0], 0, 0}
	}))
	fromPCS := mpet(3, 1, matf(3, 1, [][3]float64{{1.0 / 100, 0, 0}}, nil),
		clutf(1, 1, 255, func(x []float64) []float64 {
			return []float64{srgbEncode(icc.LabToXYZ([3]float64{x[0] * 100, 0, 0})[1])}
		}))
	return icc.Assemble(0x04300000, "prtr", "GRAY", "Lab ", []icc.Tag{
		{Sig: "wtpt", Data: icc.XYZTag(icc.D50)},
		{Sig: "D2B0", Data: toPCS}, {Sig: "D2B1", Data: toPCS},
		{Sig: "B2D0", Data: fromPCS}, {Sig: "B2D1", Data: fromPCS},
	})
}

// gammaCurves is a curve set of the device's gamma on each channel: the
// identity below 0, 16 samples of the power up to 0.25, and the power above.
func gammaCurves() []byte {
	samples := make([]float64, 16)
	for k := range samples {
		samples[k] = math.Pow(0.25*float64(k+1)/16, Gamma)
	}
	c := curf(parf(0, 1, 1, 0, 0), samf(samples), parf(0, Gamma, 1, 0, 0), 0, 0.25)
	return cvst(c, c, c)
}

// f32 appends float32 values.
func f32(b []byte, v ...float64) []byte {
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, math.Float32bits(float32(x)))
	}
	return b
}

// parf is a formula segment of the function type given and its
// parameters.
func parf(fn uint16, params ...float64) []byte {
	b := []byte("parf\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint16(b, fn)
	b = append(b, 0, 0)
	return f32(b, params...)
}

// samf is a sampled segment.
func samf(samples []float64) []byte {
	b := []byte("samf\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint32(b, uint32(len(samples)))
	return f32(b, samples...)
}

// curf is a segmented curve: the segments given as bytes, then their break
// points as float64.
func curf(parts ...any) []byte {
	var segs [][]byte
	var breaks []float64
	for _, p := range parts {
		switch v := p.(type) {
		case []byte:
			segs = append(segs, v)
		case float64:
			breaks = append(breaks, v)
		case int:
			breaks = append(breaks, float64(v))
		}
	}
	b := []byte("curf\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint16(b, uint16(len(segs)))
	b = append(b, 0, 0)
	b = f32(b, breaks...)
	return append(b, bytes.Join(segs, nil)...)
}

// cvst is a curve set element of one curve a channel.
func cvst(curves ...[]byte) []byte {
	n := len(curves)
	b := []byte("cvst\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint16(b, uint16(n))
	b = binary.BigEndian.AppendUint16(b, uint16(n))
	at := 12 + 8*n
	for _, c := range curves {
		b = binary.BigEndian.AppendUint32(b, uint32(at))
		b = binary.BigEndian.AppendUint32(b, uint32(len(c)))
		at += len(c)
	}
	return append(b, bytes.Join(curves, nil)...)
}

// matf is a matrix element of in inputs and out outputs: out rows of in
// values, and an offset for each output (zero when nil).
func matf(in, out int, rows [][3]float64, offset []float64) []byte {
	b := []byte("matf\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint16(b, uint16(in))
	b = binary.BigEndian.AppendUint16(b, uint16(out))
	for i := range out {
		b = f32(b, rows[i][:in]...)
	}
	if offset == nil {
		offset = make([]float64, out)
	}
	return f32(b, offset...)
}

// clutf is a table element of n points along each of in inputs.
func clutf(in, out, n int, grid func([]float64) []float64) []byte {
	b := []byte("clut\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint16(b, uint16(in))
	b = binary.BigEndian.AppendUint16(b, uint16(out))
	var dims [16]byte
	for k := range in {
		dims[k] = byte(n)
	}
	b = append(b, dims[:]...)
	gridPoints(in, n, func(x []float64) { b = f32(b, grid(x)...) })
	return b
}

// mpet is a multiProcessElementsType of the elements given.
func mpet(in, out int, elements ...[]byte) []byte {
	b := []byte("mpet\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint16(b, uint16(in))
	b = binary.BigEndian.AppendUint16(b, uint16(out))
	b = binary.BigEndian.AppendUint32(b, uint32(len(elements)))
	at := 16 + 8*len(elements)
	for _, e := range elements {
		b = binary.BigEndian.AppendUint32(b, uint32(at))
		b = binary.BigEndian.AppendUint32(b, uint32(len(e)))
		at += len(e)
	}
	return append(b, bytes.Join(elements, nil)...)
}
