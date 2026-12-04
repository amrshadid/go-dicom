// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"math"
)

// Varblock transforms (ISO/IEC 18181-1 §I.2.4, Table I.6), the AcStrategy
// values of the AC metadata.
const (
	acsDCT8 = iota
	acsIdentity
	acsDCT2x2
	acsDCT4x4
	acsDCT16x16
	acsDCT32x32
	acsDCT16x8
	acsDCT8x16
	acsDCT32x8
	acsDCT8x32
	acsDCT32x16
	acsDCT16x32
	acsDCT4x8
	acsDCT8x4
	acsAFV0
	acsAFV1
	acsAFV2
	acsAFV3
	acsDCT64x64
	acsDCT64x32
	acsDCT32x64
	acsDCT128x128
	acsDCT128x64
	acsDCT64x128
	acsDCT256x256
	acsDCT256x128
	acsDCT128x256
	numStrategies
)

// acsCoveredX and acsCoveredY are the width and height of each transform in
// 8x8 blocks.
var (
	acsCoveredX = [numStrategies]int{1, 1, 1, 1, 2, 4, 1, 2, 1, 4, 2, 4, 1, 1, 1, 1, 1, 1, 8, 4, 8, 16, 8, 16, 32, 16, 32}
	acsCoveredY = [numStrategies]int{1, 1, 1, 1, 2, 4, 2, 1, 4, 1, 4, 2, 1, 1, 1, 1, 1, 1, 8, 8, 4, 16, 16, 8, 32, 32, 16}
)

// acsOrder is the coefficient order (and the order of the block context
// map) each transform uses (§I.3.2): transforms of the same size class, in
// either orientation, share one.
var acsOrder = [numStrategies]int{0, 1, 1, 1, 2, 3, 4, 4, 5, 5, 6, 6, 1, 1, 1, 1, 1, 1, 7, 8, 8, 9, 10, 10, 11, 12, 12}

// numOrders is the count of distinct coefficient orders.
const numOrders = 13

// acsQuantTable is the dequantization table each transform uses (§I.2.4).
var acsQuantTable = [numStrategies]int{0, 1, 2, 3, 4, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 10, 10, 11, 12, 12, 13, 14, 14, 15, 16, 16}

// Quantization table encodings (§I.2.4.1).
const (
	qmLibrary = iota
	qmIdentity
	qmDCT2
	qmDCT4
	qmDCT4x8
	qmAFV
	qmDCT
	qmRaw
)

// quantTableRows and quantTableCols give each of the 17 tables' size in
// blocks: a table is 8*rows by 8*cols weights, in coefficient layout.
var (
	quantTableRows = [numQuantTables]int{1, 1, 1, 1, 2, 4, 1, 1, 2, 1, 1, 8, 4, 16, 8, 32, 16}
	quantTableCols = [numQuantTables]int{1, 1, 1, 1, 2, 4, 2, 4, 4, 1, 1, 8, 8, 16, 16, 32, 32}
)

// dctParams are the distance bands of a DCT weight table: per channel, a
// base weight and the relative changes between bands.
type dctParams struct {
	bands [3][]float64
}

// quantEncoding is one table's QuantEncoding (§I.2.4.1), with the
// parameters its mode uses.
type quantEncoding struct {
	mode    int
	dct     dctParams
	dct4x4  dctParams     // AFV's 4x4 part
	idw     [3][3]float64 // IDENTITY weights
	dct2w   [3][6]float64
	dct4mul [3][2]float64
	dct4x8m [3]float64
	afvw    [3][9]float64
	rawDen  float64
	raw     []int32 // 3 channels of rows*cols*64 values
}

// libraryEncodings are the default tables (§I.2.4.2, the "library").
var libraryEncodings = func() [numQuantTables]quantEncoding {
	var e [numQuantTables]quantEncoding
	dct := func(b [3][]float64) quantEncoding { return quantEncoding{mode: qmDCT, dct: dctParams{b}} }
	e[0] = dct([3][]float64{
		{3150.0, 0.0, -0.4, -0.4, -0.4, -2.0},
		{560.0, 0.0, -0.3, -0.3, -0.3, -0.3},
		{512.0, -2.0, -1.0, 0.0, -1.0, -2.0},
	})
	e[1] = quantEncoding{mode: qmIdentity, idw: [3][3]float64{
		{280.0, 3160.0, 3160.0}, {60.0, 864.0, 864.0}, {18.0, 200.0, 200.0}}}
	e[2] = quantEncoding{mode: qmDCT2, dct2w: [3][6]float64{
		{3840.0, 2560.0, 1280.0, 640.0, 480.0, 300.0},
		{960.0, 640.0, 320.0, 180.0, 140.0, 120.0},
		{640.0, 320.0, 128.0, 64.0, 32.0, 16.0}}}
	dct4x4 := dctParams{[3][]float64{
		{2200.0, 0.0, 0.0, 0.0},
		{392.0, 0.0, 0.0, 0.0},
		{112.0, -0.25, -0.25, -0.5},
	}}
	e[3] = quantEncoding{mode: qmDCT4, dct: dct4x4, dct4mul: [3][2]float64{{1, 1}, {1, 1}, {1, 1}}}
	e[4] = dct([3][]float64{
		{8996.8725711814115328, -1.3000777393353804, -0.49424529824571225, -0.439093774457103443, -0.6350101832695744, -0.90177264050827612, -1.6162099239887414},
		{3191.48366296844234752, -0.67424582104194355, -0.80745813428471001, -0.44925837484843441, -0.35865440981033403, -0.31322389111877305, -0.37615025315725483},
		{1157.50408145487200256, -2.0531423165804414, -1.4, -0.50687130033378396, -0.42708730624733904, -1.4856834539296244, -4.9209142884401604},
	})
	e[5] = dct([3][]float64{
		{15718.40830982518931456, -1.025, -0.98, -0.9012, -0.4, -0.48819395464, -0.421064, -0.27},
		{7305.7636810695983104, -0.8041958212306401, -0.7633036457487539, -0.55660379990111464, -0.49785304658857626, -0.43699592683512467, -0.40180866526242109, -0.27321683125358037},
		{3803.53173721215041536, -3.060733579805728, -2.0413270132490346, -2.0235650159727417, -0.5495389509954993, -0.4, -0.4, -0.3},
	})
	e[6] = dct([3][]float64{
		{7240.7734393502, -0.7, -0.7, -0.2, -0.2, -0.2, -0.5},
		{1448.15468787004, -0.5, -0.5, -0.5, -0.2, -0.2, -0.2},
		{506.854140754517, -1.4, -0.2, -0.5, -0.5, -1.5, -3.6},
	})
	e[7] = dct([3][]float64{
		{16283.2494710648897, -1.7812845336559429, -1.6309059012653515, -1.0382179034313539, -0.85, -0.7, -0.9, -1.2360638576849587},
		{5089.15750884921511936, -0.320049391452786891, -0.35362849922161446, -0.30340000000000003, -0.61, -0.5, -0.5, -0.6},
		{3397.77603275308720128, -0.321327362693153371, -0.34507619223117997, -0.70340000000000003, -0.9, -1.0, -1.0, -1.1754605576265209},
	})
	e[8] = dct([3][]float64{
		{13844.97076442300573, -0.97113799999999995, -0.658, -0.42026, -0.22712, -0.2206, -0.226, -0.6},
		{4798.964084220744293, -0.61125308982767057, -0.83770786552491361, -0.79014862079498627, -0.2692727459704829, -0.38272769465388551, -0.22924222653091453, -0.20719098826199578},
		{1807.236946760964614, -1.2, -1.2, -0.7, -0.7, -0.7, -0.4, -0.5},
	})
	dct4x8 := dctParams{[3][]float64{
		{2198.050556016380522, -0.96269623020744692, -0.76194253026666783, -0.6551140670773547},
		{764.3655248643528689, -0.92630200888366945, -0.9675229603596517, -0.27845290869168118},
		{527.107573587542228, -1.4594385811273854, -1.450082094097871593, -1.5843722511996204},
	}}
	e[9] = quantEncoding{mode: qmDCT4x8, dct: dct4x8, dct4x8m: [3]float64{1, 1, 1}}
	e[10] = quantEncoding{mode: qmAFV, dct: dct4x8, dct4x4: dct4x4, afvw: [3][9]float64{
		{3072.0, 3072.0, 256.0, 256.0, 256.0, 414.0, 0.0, 0.0, 0.0},
		{1024.0, 1024.0, 50, 50, 50, 58.0, 0.0, 0.0, 0.0},
		{384.0, 384.0, 12.0, 12.0, 12.0, 22.0, -0.25, -0.25, -0.25},
	}}
	// The transforms of 64 pixels and more share band shapes and differ in
	// their base weights.
	big := func(m float64, b0 [3]float64) quantEncoding {
		return dct([3][]float64{
			{m * b0[0], -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
			{m * b0[1], -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
			{m * b0[2], -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
		})
	}
	sq := [3]float64{26629.073922049845, 9311.3238710010046, 4992.2486445538634}
	rect := [3]float64{23629.073922049845, 8611.3238710010046, 4492.2486445538634}
	e[11] = big(0.9, sq)
	e[12] = big(0.65, rect)
	e[13] = big(1.8, sq)
	e[14] = big(1.3, rect)
	e[15] = big(3.6, sq)
	e[16] = big(2.6, rect)
	return e
}()

// Default LF dequantization steps (§G.1.2): X, Y and B.
var defaultLFQuant = [3]float32{1.0 / 4096, 1.0 / 512, 1.0 / 256}

const almostZero = 1e-8

var errBadQuantTable = errors.New("jpegxl: invalid quantization table")

// bandMult turns a coded band change into a ratio (§I.2.4.2).
func bandMult(v float64) float64 {
	if v > 0 {
		return 1 + v
	}
	return 1 / (1 - v)
}

// quantWeights computes the weights of a rows x cols table from distance
// bands (§I.2.4.2): the weight at each frequency interpolates
// geometrically between the bands its distance from the origin falls in.
func quantWeights(rows, cols int, p dctParams, out []float64) error {
	for c := 0; c < 3; c++ {
		b := p.bands[c]
		n := len(b)
		bands := make([]float64, n)
		bands[0] = b[0]
		if bands[0] < almostZero {
			return errBadQuantTable
		}
		for i := 1; i < n; i++ {
			bands[i] = bands[i-1] * bandMult(b[i])
			if bands[i] < almostZero {
				return errBadQuantTable
			}
		}
		scale := float64(n-1) / (math.Sqrt2 + 1e-6)
		rcpCol := scale / float64(cols-1)
		rcpRow := scale / float64(rows-1)
		for y := 0; y < rows; y++ {
			dy := float64(y) * rcpRow
			for x := 0; x < cols; x++ {
				dx := float64(x) * rcpCol
				w := bands[0]
				if n > 1 {
					d := math.Sqrt(dx*dx + dy*dy)
					w = interpolateBands(d, bands)
				}
				out[c*rows*cols+y*cols+x] = w
			}
		}
	}
	return nil
}

func interpolateBands(pos float64, bands []float64) float64 {
	idx := int(pos)
	if idx+1 >= len(bands) {
		idx = len(bands) - 2
	}
	a, b := bands[idx], bands[idx+1]
	return a * math.Pow(b/a, pos-float64(idx))
}

// computeQuantTable returns the dequantization multipliers (the reciprocal
// weights) of table t for its three channels, in coefficient layout.
func computeQuantTable(enc *quantEncoding, t int) ([]float32, error) {
	rows, cols := 8*quantTableRows[t], 8*quantTableCols[t]
	num := rows * cols
	w := make([]float64, 3*num)
	switch enc.mode {
	case qmIdentity:
		for c := 0; c < 3; c++ {
			for i := 0; i < 64; i++ {
				w[64*c+i] = enc.idw[c][0]
			}
			w[64*c+1] = enc.idw[c][1]
			w[64*c+8] = enc.idw[c][1]
			w[64*c+9] = enc.idw[c][2]
		}
	case qmDCT2:
		for c := 0; c < 3; c++ {
			s := w[64*c : 64*c+64]
			d := enc.dct2w[c]
			s[1], s[8] = d[0], d[0]
			s[9] = d[1]
			for y := 0; y < 2; y++ {
				for x := 0; x < 2; x++ {
					s[y*8+x+2] = d[2]
					s[(y+2)*8+x] = d[2]
					s[(y+2)*8+x+2] = d[3]
				}
			}
			for y := 0; y < 4; y++ {
				for x := 0; x < 4; x++ {
					s[y*8+x+4] = d[4]
					s[(y+4)*8+x] = d[4]
					s[(y+4)*8+x+4] = d[5]
				}
			}
			s[0] = 1
		}
	case qmDCT4:
		var w4 [48]float64
		if err := quantWeights(4, 4, enc.dct, w4[:]); err != nil {
			return nil, err
		}
		for c := 0; c < 3; c++ {
			for y := 0; y < 8; y++ {
				for x := 0; x < 8; x++ {
					w[c*num+y*8+x] = w4[c*16+(y/2)*4+x/2]
				}
			}
			w[c*num+1] /= enc.dct4mul[c][0]
			w[c*num+8] /= enc.dct4mul[c][0]
			w[c*num+9] /= enc.dct4mul[c][1]
		}
	case qmDCT4x8:
		var w48 [96]float64
		if err := quantWeights(4, 8, enc.dct, w48[:]); err != nil {
			return nil, err
		}
		for c := 0; c < 3; c++ {
			for y := 0; y < 8; y++ {
				for x := 0; x < 8; x++ {
					w[c*num+y*8+x] = w48[c*32+(y/2)*8+x]
				}
			}
			w[c*num+8] /= enc.dct4x8m[c]
		}
	case qmDCT:
		if err := quantWeights(rows, cols, enc.dct, w); err != nil {
			return nil, err
		}
	case qmRaw:
		if len(enc.raw) != 3*num {
			return nil, errBadQuantTable
		}
		for i, q := range enc.raw {
			w[i] = 1 / (enc.rawDen * float64(q))
		}
	case qmAFV:
		if err := afvWeights(enc, w); err != nil {
			return nil, err
		}
	default:
		return nil, errBadQuantTable
	}
	out := make([]float32, 3*num)
	for i, v := range w {
		if v >= 1/almostZero || v < almostZero || math.IsNaN(v) {
			return nil, errBadQuantTable
		}
		out[i] = float32(1 / v)
	}
	return out, nil
}

// afvFreqs are the frequencies of the AFV 4x4 basis functions (§I.2.4.2),
// which place their weights among the bands.
var afvFreqs = [16]float64{
	0, 0, 0.8517778890324296, 5.37778436506804,
	0, 0, 4.734747904497923, 5.449245381693219,
	1.6598270267479331, 4, 7.275749096817861, 10.423227632456525,
	2.662932286148962, 7.630657783650829, 8.962388608184032, 12.97166202570235,
}

func afvWeights(enc *quantEncoding, w []float64) error {
	var w48 [96]float64
	if err := quantWeights(4, 8, enc.dct, w48[:]); err != nil {
		return err
	}
	var w44 [48]float64
	if err := quantWeights(4, 4, enc.dct4x4, w44[:]); err != nil {
		return err
	}
	const lo = 0.8517778890324296
	const hi = 12.97166202570235 - lo + 1e-6
	for c := 0; c < 3; c++ {
		a := enc.afvw[c]
		var bands [4]float64
		bands[0] = a[5]
		if bands[0] < almostZero {
			return errBadQuantTable
		}
		for i := 1; i < 4; i++ {
			bands[i] = bands[i-1] * bandMult(a[i+5])
			if bands[i] < almostZero {
				return errBadQuantTable
			}
		}
		s := w[c*64 : c*64+64]
		s[0] = 1
		s[1*8+0] = a[0] // (x 0, y 1)
		s[0*8+1] = a[1]
		s[2*8+0] = a[2]
		s[0*8+2] = a[3]
		s[2*8+2] = a[4]
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				if x < 2 && y < 2 {
					continue
				}
				pos := (afvFreqs[y*4+x] - lo) * 3 / hi
				s[2*y*8+2*x] = interpolateBands(pos, bands[:])
			}
		}
		for y := 0; y < 4; y++ {
			for x := 0; x < 8; x++ {
				if x == 0 && y == 0 {
					continue
				}
				s[(2*y+1)*8+x] = w48[c*32+y*8+x]
			}
		}
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				if x == 0 && y == 0 {
					continue
				}
				s[2*y*8+2*x+1] = w44[c*16+y*4+x]
			}
		}
	}
	return nil
}

// readDCTParams reads distance bands (§I.2.4.1); the first band is coded
// divided by 64.
func readDCTParams(br *bitReader) (dctParams, error) {
	n := int(br.readBits(4)) + 1
	var p dctParams
	for c := 0; c < 3; c++ {
		p.bands[c] = make([]float64, n)
		for i := 0; i < n; i++ {
			v, err := br.readF16()
			if err != nil {
				return p, err
			}
			p.bands[c][i] = float64(v)
		}
		if p.bands[c][0] < almostZero {
			return p, errBadQuantTable
		}
		p.bands[c][0] *= 64
	}
	return p, br.err
}
