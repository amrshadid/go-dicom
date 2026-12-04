// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "math"

// The inverse transforms of VarDCT (ISO/IEC 18181-1 §I.2.4 and §I.2.5).
//
// Every DCT here is the scaled one of the standard: the inverse of N
// coefficients c is x[n] = c[0] + sum over k > 0 of c[k] * sqrt(2) *
// cos((2n+1) k pi / 2N), so the first coefficient is the mean of the
// samples. A block R pixels high and C wide keeps its coefficients with the
// smaller dimension as rows: when R < C coefficient (fy, fx) sits at
// fy*C+fx, otherwise at fx*R+fy. Dequantization tables, coefficient orders
// and the lowest frequencies taken from the LF image all use that layout.

// wcMultipliers[log2 n] holds 1/(2 cos((i+1/2) pi / n)) for i < n/2, the
// butterfly weights of the recursive inverse DCT of size n.
var wcMultipliers = func() [9][]float32 {
	var t [9][]float32
	for l := 2; l <= 8; l++ {
		n := 1 << l
		w := make([]float32, n/2)
		for i := range w {
			w[i] = float32(1 / (2 * math.Cos((float64(i)+0.5)*math.Pi/float64(n))))
		}
		t[l] = w
	}
	return t
}()

// idct1 computes the scaled inverse DCT of v in place; len(v) is a power of
// two up to 256 and tmp holds at least 2*len(v) values. It is the even-odd
// recursion: the even coefficients make a half-size inverse DCT, the odd
// ones (after summing neighbors) another, and a butterfly joins them.
func idct1(v, tmp []float32) {
	n := len(v)
	switch n {
	case 1:
		return
	case 2:
		a, b := v[0], v[1]
		v[0], v[1] = a+b, a-b
		return
	}
	h := n / 2
	even, odd := tmp[:h], tmp[h:n]
	for i := 0; i < h; i++ {
		even[i] = v[2*i]
		odd[i] = v[2*i+1]
	}
	idct1(even, tmp[n:])
	for i := h - 1; i > 0; i-- {
		odd[i] += odd[i-1]
	}
	odd[0] *= math.Sqrt2
	idct1(odd, tmp[n:])
	w := wcMultipliers[log2Small(n)]
	for i := 0; i < h; i++ {
		m := w[i] * odd[i]
		v[i] = even[i] + m
		v[n-1-i] = even[i] - m
	}
}

func log2Small(n int) int {
	l := 0
	for 1<<l < n {
		l++
	}
	return l
}

// idctScratch is the working memory of idct2: column and row vectors, the
// recursion's scratch and the intermediate block.
type idctScratch struct {
	vec   [256]float32
	tmp   [512]float32
	block []float32
}

// idct2 computes the inverse DCT of an R x C block (rows x columns of
// pixels) from coefficients in the layout described above, writing pixels
// at out[y*stride+x].
func idct2(coef []float32, rows, cols int, out []float32, stride int, s *idctScratch) {
	if cap(s.block) < rows*cols {
		s.block = make([]float32, rows*cols)
	}
	blk := s.block[:rows*cols]
	at := func(fy, fx int) float32 {
		if rows < cols {
			return coef[fy*cols+fx]
		}
		return coef[fx*rows+fy]
	}
	// Columns first: for each horizontal frequency, the vertical inverse
	// over the vertical frequencies, giving blk[y*cols+fx].
	v := s.vec[:rows]
	for fx := 0; fx < cols; fx++ {
		for fy := 0; fy < rows; fy++ {
			v[fy] = at(fy, fx)
		}
		idct1(v, s.tmp[:])
		for y := 0; y < rows; y++ {
			blk[y*cols+fx] = v[y]
		}
	}
	for y := 0; y < rows; y++ {
		r := blk[y*cols : (y+1)*cols]
		idct1(r, s.tmp[:])
		copy(out[y*stride:y*stride+cols], r)
	}
}

// resampleScale is the factor of §I.2.5 that turns frequency i of a DCT
// over n blocks of LF values into the same frequency of the DCT over 8n
// pixels: the reciprocal of the product of cos(i pi / 2N) over N = 8n, 4n
// and 2n. An LF value is the mean of its 8 x 8 block, and averaging
// attenuates frequency i by that product, which this undoes.
func resampleScale(n, i int) float64 {
	if n == 1 {
		return 1
	}
	N := float64(8 * n)
	f := float64(i)
	return 1 / (math.Cos(f*math.Pi/(2*N)) * math.Cos(f*math.Pi/N) * math.Cos(f*math.Pi/(N/2)))
}

// dctBasis returns B_n(k, x) = 1 for k = 0, else sqrt(2) cos((2x+1) k pi /
// 2n), the basis of the scaled DCT.
func dctBasis(n, k, x int) float64 {
	if k == 0 {
		return 1
	}
	return math.Sqrt2 * math.Cos(float64(2*x+1)*float64(k)*math.Pi/float64(2*n))
}

// lowestFrequencies fills the cy x cx lowest coefficients of a transform
// covering cx by cy blocks from its blocks' LF values (§I.2.5): the forward
// scaled DCT of those values, rescaled to the larger transform. dc is read
// at dc[y*dcStride+x]; coef has the transform's layout, 8*max(cx, cy) wide.
func lowestFrequencies(dc []float32, dcStride, cx, cy int, coef []float32) {
	if cx == 1 && cy == 1 {
		coef[0] = dc[0]
		return
	}
	stride := 8 * max(cx, cy)
	inv := 1 / float64(cx*cy)
	for fy := 0; fy < cy; fy++ {
		for fx := 0; fx < cx; fx++ {
			var sum float64
			for y := 0; y < cy; y++ {
				by := dctBasis(cy, fy, y)
				for x := 0; x < cx; x++ {
					sum += float64(dc[y*dcStride+x]) * by * dctBasis(cx, fx, x)
				}
			}
			v := float32(sum * inv * resampleScale(cy, fy) * resampleScale(cx, fx))
			if cy < cx {
				coef[fy*stride+fx] = v
			} else {
				coef[fx*stride+fy] = v
			}
		}
	}
}

// transformToPixels inverts one varblock's transform (§I.2.4) from its
// dequantized coefficients, writing pixels at out[y*stride+x].
func transformToPixels(strategy int, coef []float32, out []float32, stride int, s *idctScratch) {
	switch strategy {
	case acsIdentity:
		transformIdentity(coef, out, stride)
	case acsDCT8x4:
		dcs := [2]float32{coef[0] + coef[8], coef[0] - coef[8]}
		var blk [32]float32
		for x := 0; x < 2; x++ {
			blk[0] = dcs[x]
			for iy := 0; iy < 4; iy++ {
				for ix := 0; ix < 8; ix++ {
					if ix|iy != 0 {
						blk[iy*8+ix] = coef[(x+iy*2)*8+ix]
					}
				}
			}
			idct2(blk[:], 8, 4, out[x*4:], stride, s)
		}
	case acsDCT4x8:
		dcs := [2]float32{coef[0] + coef[8], coef[0] - coef[8]}
		var blk [32]float32
		for y := 0; y < 2; y++ {
			blk[0] = dcs[y]
			for iy := 0; iy < 4; iy++ {
				for ix := 0; ix < 8; ix++ {
					if ix|iy != 0 {
						blk[iy*8+ix] = coef[(y+iy*2)*8+ix]
					}
				}
			}
			idct2(blk[:], 4, 8, out[y*4*stride:], stride, s)
		}
	case acsDCT4x4:
		dcs := cornerSums(coef)
		var blk [16]float32
		for y := 0; y < 2; y++ {
			for x := 0; x < 2; x++ {
				blk[0] = dcs[y*2+x]
				for iy := 0; iy < 4; iy++ {
					for ix := 0; ix < 4; ix++ {
						if ix|iy != 0 {
							blk[iy*4+ix] = coef[(y+iy*2)*8+x+ix*2]
						}
					}
				}
				idct2(blk[:], 4, 4, out[y*4*stride+x*4:], stride, s)
			}
		}
	case acsDCT2x2:
		var c [64]float32
		copy(c[:], coef[:64])
		idct2Top(&c, 2)
		idct2Top(&c, 4)
		idct2Top(&c, 8)
		for y := 0; y < 8; y++ {
			copy(out[y*stride:y*stride+8], c[y*8:y*8+8])
		}
	case acsAFV0, acsAFV1, acsAFV2, acsAFV3:
		transformAFV(strategy-acsAFV0, coef, out, stride, s)
	default:
		cx, cy := acsCoveredX[strategy], acsCoveredY[strategy]
		idct2(coef, 8*cy, 8*cx, out, stride, s)
	}
}

// cornerSums returns the four 2x2 Hadamard combinations of the corner
// coefficients, the DC values of the four 4x4 quadrants.
func cornerSums(coef []float32) [4]float32 {
	b00, b01, b10, b11 := coef[0], coef[1], coef[8], coef[9]
	return [4]float32{
		b00 + b01 + b10 + b11,
		b00 + b01 - b10 - b11,
		b00 - b01 + b10 - b11,
		b00 - b01 - b10 + b11,
	}
}

// idct2Top undoes one level of the DCT2x2 pyramid: each 2x2 group of
// coefficients in the top-left s x s corner becomes four values.
func idct2Top(c *[64]float32, s int) {
	var t [64]float32
	h := s / 2
	for y := 0; y < h; y++ {
		for x := 0; x < h; x++ {
			c00 := c[y*8+x]
			c01 := c[y*8+h+x]
			c10 := c[(y+h)*8+x]
			c11 := c[(y+h)*8+h+x]
			t[y*2*8+x*2] = c00 + c01 + c10 + c11
			t[y*2*8+x*2+1] = c00 + c01 - c10 - c11
			t[(y*2+1)*8+x*2] = c00 - c01 + c10 - c11
			t[(y*2+1)*8+x*2+1] = c00 - c01 - c10 + c11
		}
	}
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			c[y*8+x] = t[y*8+x]
		}
	}
}

// transformIdentity inverts the IDENTITY transform: four 4x4 quadrants
// whose samples are coded as differences from a mean the corner
// coefficients carry.
func transformIdentity(coef []float32, out []float32, stride int) {
	dcs := cornerSums(coef)
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			var residual float32
			for iy := 0; iy < 4; iy++ {
				for ix := 0; ix < 4; ix++ {
					if ix|iy != 0 {
						residual += coef[(y+iy*2)*8+x+ix*2]
					}
				}
			}
			center := dcs[y*2+x] - residual*(1.0/16)
			out[(4*y+1)*stride+4*x+1] = center
			for iy := 0; iy < 4; iy++ {
				for ix := 0; ix < 4; ix++ {
					if ix == 1 && iy == 1 {
						continue
					}
					out[(y*4+iy)*stride+x*4+ix] = coef[(y+iy*2)*8+x+ix*2] + center
				}
			}
			out[y*4*stride+x*4] = coef[(y+2)*8+x+2] + center
		}
	}
}

// transformAFV inverts an AFV transform: a 4x4 AFV corner (kind selects
// which), a 4x4 DCT beside it and a 4x8 DCT over the other half.
func transformAFV(kind int, coef []float32, out []float32, stride int, s *idctScratch) {
	afvX, afvY := kind&1, kind/2
	b00, b01, b10 := coef[0], coef[1], coef[8]
	dcs := [3]float32{(b00 + b10 + b01) * 4, b00 + b10 - b01, b00 - b10}
	var c4 [16]float32
	c4[0] = dcs[0]
	for iy := 0; iy < 4; iy++ {
		for ix := 0; ix < 4; ix++ {
			if ix|iy != 0 {
				c4[iy*4+ix] = coef[iy*2*8+ix*2]
			}
		}
	}
	var px [16]float32
	for i := 0; i < 16; i++ {
		var sum float32
		for j := 0; j < 16; j++ {
			sum += c4[j] * afvBasis[16*j+i]
		}
		px[i] = sum
	}
	for iy := 0; iy < 4; iy++ {
		for ix := 0; ix < 4; ix++ {
			sy, sx := iy, ix
			if afvY == 1 {
				sy = 3 - iy
			}
			if afvX == 1 {
				sx = 3 - ix
			}
			out[(iy+afvY*4)*stride+afvX*4+ix] = px[sy*4+sx]
		}
	}
	var blk [32]float32
	blk[0] = dcs[1]
	for iy := 0; iy < 4; iy++ {
		for ix := 0; ix < 4; ix++ {
			if ix|iy != 0 {
				blk[iy*4+ix] = coef[iy*2*8+ix*2+1]
			}
		}
	}
	off := afvY * 4 * stride
	if afvX == 0 {
		off += 4
	}
	idct2(blk[:16], 4, 4, out[off:], stride, s)
	blk[0] = dcs[2]
	for iy := 0; iy < 4; iy++ {
		for ix := 0; ix < 8; ix++ {
			if ix|iy != 0 {
				blk[iy*8+ix] = coef[(1+iy*2)*8+ix]
			}
		}
	}
	off = 0
	if afvY == 0 {
		off = 4 * stride
	}
	idct2(blk[:], 4, 8, out[off:], stride, s)
}
