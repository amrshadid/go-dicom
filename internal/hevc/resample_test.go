package hevc

import (
	"testing"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// TestResampling: the scale factors and default chroma phase of 2x
// spatial scalability, and motion vectors scaled with it, rounded away
// from zero as H.8.1.4.2 does.
func TestResampling(t *testing.T) {
	a := layerSPS(960, 540, 1, 8, 8)
	b := layerSPS(1920, 1080, 1, 8, 8)
	r := newResampling(a, b, nil)
	if r.equal || !r.sameDepth || !r.valid(a, b) {
		t.Fatalf("equal %v, same depth %v, valid %v", r.equal, r.sameDepth, r.valid(a, b))
	}
	if r.scaleX != 1<<15 || r.scaleY != 1<<15 || r.phaseYC != 4 || r.mvScaleX != 512 || r.mvScaleY != 512 {
		t.Errorf("scale %d %d, PhaseVerC %d, motion scale %d %d", r.scaleX, r.scaleY, r.phaseYC, r.mvScaleX, r.mvScaleY)
	}
	for _, c := range []struct{ v, s, want int }{
		{3, 512, 6}, {-3, 512, -6}, {-1, 384, -1}, {1, 300, 1}, {-1, 300, -1}, {7, 256, 7},
		{30000, 4095, 32767}, {-30000, 4095, -32768},
	} {
		if got := scaleBaseMV(c.v, c.s); got != c.want {
			t.Errorf("scaleBaseMV(%d, %d) = %d, want %d", c.v, c.s, got, c.want)
		}
	}
	if same := newResampling(a, a, nil); !same.equal || !same.sameDepth {
		t.Errorf("a layer of the same size and depth is resampled")
	}
	if !newResampling(a, layerSPS(960, 540, 1, 10, 10), nil).equal {
		t.Errorf("a layer of another bit depth only moves samples")
	}
}

// layerSPS is the part of a sequence parameter set resampling reads.
func layerSPS(w, h, chroma, depth, depthC int) *video.HEVCSPS {
	s := &video.HEVCSPS{PicWidth: w, PicHeight: h, ChromaFormatIDC: chroma, BitDepthLuma: depth, BitDepthChroma: depthC,
		SubWidthC: 1, SubHeightC: 1}
	switch chroma {
	case 1:
		s.SubWidthC, s.SubHeightC = 2, 2
	case 2:
		s.SubWidthC = 2
	}
	return s
}

// layerPicture is a picture of sps whose samples, and the motion of whose
// 16x16 blocks, come from b.
func layerPicture(sps *video.HEVCSPS, b []byte) *frameBuf {
	at := 0
	next := func() int {
		if len(b) == 0 {
			return 0
		}
		at++
		return int(b[at%len(b)])
	}
	p := &refpic.Picture[uint16]{}
	fill := func(pl *refpic.Plane[uint16], w, h, depth int) {
		pl.Pix = make([]uint16, w*h)
		pl.Width, pl.Height, pl.Stride = w, h, w
		for i := range pl.Pix {
			pl.Pix[i] = uint16((next()<<8 | next()) & (1<<depth - 1))
		}
	}
	fill(&p.Y, sps.PicWidth, sps.PicHeight, sps.BitDepthLuma)
	if sps.ChromaFormatIDC != 0 {
		fill(&p.Cb, sps.PicWidth/sps.SubWidthC, sps.PicHeight/sps.SubHeightC, sps.BitDepthChroma)
		fill(&p.Cr, sps.PicWidth/sps.SubWidthC, sps.PicHeight/sps.SubHeightC, sps.BitDepthChroma)
	}
	f := &frameBuf{sps: sps, pic: p, colW: (sps.PicWidth + 15) >> 4}
	f.col = make([]colMotion, f.colW*((sps.PicHeight+15)>>4))
	for i := range f.col {
		m := &f.col[i]
		m.pred[0], m.pred[1] = next()&1 != 0, next()&1 != 0
		m.mv[0] = refpic.MV{X: int16(next()<<8 | next()), Y: int16(next()<<8 | next())}
		m.mv[1] = refpic.MV{X: int16(next()<<8 | next()), Y: int16(next()<<8 | next())}
	}
	return f
}

// checkPlanes fails t when a sample of f is above its bit depth.
func checkPlanes(t *testing.T, f *frameBuf, depth, depthC int) {
	t.Helper()
	for c, pl := range []*refpic.Plane[uint16]{&f.pic.Y, &f.pic.Cb, &f.pic.Cr} {
		top := uint16(1)<<depth - 1
		if c > 0 {
			top = uint16(1)<<depthC - 1
		}
		for _, v := range pl.Pix {
			if v > top {
				t.Fatalf("plane %d: a sample of %d above %d", c, v, top)
			}
		}
	}
}

// FuzzResample: inter-layer resampling of any sizes, offsets, phases and
// bit depths the decoder accepts makes a picture of the current layer's
// size with samples within its bit depths.
func FuzzResample(f *testing.F) {
	f.Add([]byte{15, 8, 15, 8, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, []byte{1, 2, 3})
	f.Add([]byte{7, 7, 3, 2, 1, 2, 2, 4, 0, 252, 0, 2, 2, 0, 0, 1, 7, 9, 3, 30, 1, 9}, []byte{200, 17, 99, 255})
	f.Add([]byte{3, 5, 9, 1, 3, 4, 1, 0, 8, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, []byte{0, 255})
	f.Fuzz(func(t *testing.T, p, samples []byte) {
		if len(p) < 22 {
			return
		}
		chroma := int(p[4] % 4)
		depthA := 8 + int(p[5]%5)
		depthB := min(16, depthA+int(p[6]%4))
		wA, hA := 8*(1+int(p[0]%12)), 8*(1+int(p[1]%12))
		a := layerSPS(wA, hA, chroma, depthA, depthA)
		b := layerSPS(wA+8*int(p[2]%12), hA+8*int(p[3]%12), chroma, depthB, depthB)
		o := &video.HEVCRefLocOffsets{ScaledPresent: true, RegionPresent: true, PhasePresent: p[15]&1 != 0}
		for k := range 4 {
			o.Scaled[k] = 2 * int(int8(p[7+k])/8)
			o.Region[k] = 2 * int(int8(p[11+k])/8)
		}
		o.PhaseHorLuma, o.PhaseVerLuma = int(p[16]%32), int(p[17]%32)
		o.PhaseHorChroma, o.PhaseVerChroma = int(p[18]%32)-8, int(p[19]%32)-8
		r := newResampling(a, b, o)
		if r.equal && r.sameDepth || !r.valid(a, b) {
			return
		}
		src := layerPicture(a, samples)
		d := &decoder{}
		dst := d.resampled(0, src, &r, b, p[20]&1 != 0)
		if dst.pic.Y.Width != b.PicWidth || dst.pic.Y.Height != b.PicHeight || len(dst.col) != dst.colW*((b.PicHeight+15)>>4) {
			t.Fatalf("a picture of %dx%d for %dx%d", dst.pic.Y.Width, dst.pic.Y.Height, b.PicWidth, b.PicHeight)
		}
		checkPlanes(t, dst, depthB, depthB)
	})
}

// FuzzColorMap: color gamut scalability's mapping of a 4:2:0 picture
// through any table the parser accepts keeps samples within the table's
// output bit depths.
func FuzzColorMap(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 0, 4, 4}, []byte{1, 2, 3, 4, 5})
	f.Add([]byte{1, 3, 2, 2, 0, 3, 1, 9}, []byte{255, 0, 128, 7})
	f.Fuzz(func(t *testing.T, p, coef []byte) {
		if len(p) < 8 {
			return
		}
		m := &video.HEVCColorMapping{OctantDepth: int(p[0] % 2), YPartNumLog2: int(p[1] % 4)}
		m.InputDepthY, m.InputDepthC = 8+int(p[2]%5), 8+int(p[3]%5)
		m.OutputDepthY, m.OutputDepthC = 8+int(p[4]%9), 8+int(p[5]%9)
		if m.MappingShift() < 1 {
			return
		}
		m.ThresholdU, m.ThresholdV = int(p[6])<<(m.InputDepthC-8), int(p[7])<<(m.InputDepthC-8)
		m.YSize, m.CSize = 1<<(m.OctantDepth+m.YPartNumLog2), 1<<m.OctantDepth
		m.Cuboids = make([][4][3]int32, m.YSize*m.CSize*m.CSize)
		k := 0
		for i := range m.Cuboids {
			for v := range 4 {
				for c := range 3 {
					if len(coef) > 1 {
						m.Cuboids[i][v][c] = int32(int16(uint16(coef[k%len(coef)])<<8 | uint16(coef[(k+1)%len(coef)])))
					}
					k += 2
				}
			}
		}
		w, h := 2*(1+int(p[0]%9)), 2*(1+int(p[1]%9))
		a := layerSPS(w, h, 1, m.InputDepthY, m.InputDepthC)
		src := layerPicture(a, coef)
		d := &decoder{}
		dst := d.colorMapped(0, src, m)
		if dst.sps.BitDepthLuma != m.OutputDepthY || dst.pic.Y.Width != w || dst.pic.Cb.Height != h/2 {
			t.Fatalf("a picture of %d bits, %dx%d", dst.sps.BitDepthLuma, dst.pic.Y.Width, dst.pic.Cb.Height)
		}
		checkPlanes(t, dst, m.OutputDepthY, m.OutputDepthC)
	})
}
