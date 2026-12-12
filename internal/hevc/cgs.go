package hevc

import (
	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// colorMap maps the samples of src, a 4:2:0 picture of a reference layer,
// through the 3D look-up table m into dst, at the table's output bit
// depths (H.8.1.4.3): each luma sample by its own value and the chroma
// around it, each chroma sample by the luma above it and itself.
func colorMap(dst, src *refpic.Picture[uint16], m *video.HEVCColorMapping) {
	shift := uint(m.MappingShift())
	off := int32(1) << (shift - 1)
	maxY, maxC := int32(1)<<m.OutputDepthY-1, int32(1)<<m.OutputDepthC-1
	clip := func(v, hi int32) uint16 { return uint16(min(max(v, 0), hi)) }
	at := func(p *refpic.Plane[uint16], x, y int) int32 { return int32(p.Pix[y*p.Stride+x]) }
	mapY := func(y, u, v int32) uint16 {
		c := m.Cuboid(int(y), int(u), int(v))
		return clip((c[0][0]*y+c[1][0]*u+c[2][0]*v+off)>>shift+c[3][0], maxY)
	}
	ys, us, vs := &src.Y, &src.Cb, &src.Cr
	wc, hc := us.Width, us.Height
	for yc := range hc {
		prev, next := max(yc-1, 0), min(yc+1, hc-1)
		y0, y1 := 2*yc, min(2*yc+1, ys.Height-1)
		for xc := range wc {
			x0, x1 := 2*xc, min(2*xc+1, ys.Width-1)
			xn := min(xc+1, wc-1)
			u, v := at(us, xc, yc), at(vs, xc, yc)
			up, vp := at(us, xc, prev), at(vs, xc, prev)
			un, vn := at(us, xc, next), at(vs, xc, next)
			a, b := at(us, xn, yc)+u, at(vs, xn, yc)+v
			y00, y01, y10, y11 := at(ys, x0, y0), at(ys, x1, y0), at(ys, x0, y1), at(ys, x1, y1)
			dy := &dst.Y
			dy.Pix[y0*dy.Stride+x0] = mapY(y00, (up+3*u+2)>>2, (vp+3*v+2)>>2)
			dy.Pix[y0*dy.Stride+x1] = mapY(y01, (3*a+up+at(us, xn, prev)+4)>>3, (3*b+vp+at(vs, xn, prev)+4)>>3)
			dy.Pix[y1*dy.Stride+x0] = mapY(y10, (un+3*u+2)>>2, (vn+3*v+2)>>2)
			dy.Pix[y1*dy.Stride+x1] = mapY(y11, (3*a+un+at(us, xn, next)+4)>>3, (3*b+vn+at(vs, xn, next)+4)>>3)
			ya := (y00 + y10 + 1) >> 1
			c := m.Cuboid(int(ya), int(u), int(v))
			dst.Cb.Pix[yc*dst.Cb.Stride+xc] = clip((c[0][1]*ya+c[1][1]*u+c[2][1]*v+off)>>shift+c[3][1], maxC)
			dst.Cr.Pix[yc*dst.Cr.Stride+xc] = clip((c[0][2]*ya+c[1][2]*u+c[2][2]*v+off)>>shift+c[3][2], maxC)
		}
	}
}

// colorMapped is the picture of the reference layer f mapped through the
// color mapping table m of the current picture, at its output bit depths:
// a picture of the same size and motion, kept in d.cgs for the i-th
// active reference layer.
func (d *decoder) colorMapped(i int, f *frameBuf, m *video.HEVCColorMapping) *frameBuf {
	for len(d.cgs) <= i {
		d.cgs = append(d.cgs, &frameBuf{pic: &refpic.Picture[uint16]{}})
	}
	dst := d.cgs[i]
	p, s := dst.pic, f.pic
	for _, pl := range [3][2]*refpic.Plane[uint16]{{&p.Y, &s.Y}, {&p.Cb, &s.Cb}, {&p.Cr, &s.Cr}} {
		pl[0].Pix = resize(pl[0].Pix, pl[1].Width*pl[1].Height)
		pl[0].Width, pl[0].Height, pl[0].Stride = pl[1].Width, pl[1].Height, pl[1].Width
	}
	colorMap(p, s, m)
	sps := *f.sps
	sps.BitDepthLuma, sps.BitDepthChroma = m.OutputDepthY, m.OutputDepthC
	p.POC = s.POC
	dst.index, dst.typ, dst.sps, dst.pps, dst.broken, dst.au, dst.layer = -1, f.typ, &sps, f.pps, false, f.au, f.layer
	dst.col, dst.colW = f.col, f.colW
	dst.y, dst.cb, dst.cr, dst.yStride, dst.cStride = p.Y.Pix, p.Cb.Pix, p.Cr.Pix, p.Y.Stride, p.Cb.Stride
	return dst
}
