package hevc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// LayerKind is how a layer of a multilayer stream stands to its base
// layer.
type LayerKind int

// The kinds of layer.
const (
	// KindBase is the base layer, nuh_layer_id 0, whose pictures Decode
	// gives; or, in a stream without pictures of layer 0, the lowest
	// layer predicted from no other, which Decode gives in its place.
	KindBase LayerKind = iota
	// KindView is another view (MV-HEVC, Annex G): a ViewOrderIdx of its
	// own.
	KindView
	// KindSpatial is a layer of larger pictures than those it is
	// predicted from (SHVC spatial scalability, Annex H).
	KindSpatial
	// KindQuality is a layer of pictures of the same size as those it is
	// predicted from: SNR, bit depth or color gamut scalability.
	KindQuality
	// KindAuxiliary is an alpha plane or a depth map (AuxId, F.7.4.3.1.1).
	KindAuxiliary
)

// Layer describes one layer of a stream, as Layers lists it.
type Layer struct {
	// ID is nuh_layer_id.
	ID   int
	Kind LayerKind
	// ViewID is ViewId, and -1 when the stream has no views
	// (scalability_mask_flag[1] is 0). DependencyID is DependencyId, and
	// -1 without spatial or quality scalability. AuxID is AuxId: 1 for
	// alpha, 2 for depth, 0 for a primary picture.
	ViewID, DependencyID, AuxID int
	// RefLayers are the nuh_layer_id of the layers it is predicted from
	// directly.
	RefLayers []int
	// Width and Height are the size of its pictures after the
	// conformance window; ChromaFormat and BitDepth, BitDepthChroma their
	// sampling.
	Width, Height                          int
	ChromaFormat, BitDepth, BitDepthChroma int
}

// streamHeaders reads the stream's first video parameter set and its
// first sequence parameter set of layer 0, and the layers that have
// slices, a bit each.
func streamHeaders(ctx context.Context, src io.ReaderAt, size int64) (*video.HEVCVPS, *video.HEVCSPS, uint64, error) {
	var vps *video.HEVCVPS
	var sps *video.HEVCSPS
	var vcl uint64
	n := 0
	codec, err := video.EachUnit(src, size, func(u []byte) error {
		if n++; n&255 == 1 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if len(u) < 3 {
			return nil
		}
		typ := int(u[0] >> 1 & 0x3F)
		layer := int(u[0]&1)<<5 | int(u[1]>>3)
		switch {
		case typ == video.HEVCNALVPS && vps == nil:
			vps, _ = video.ParseHEVCVPS(video.Unescape(u[2:]))
		case typ == video.HEVCNALSPS && layer == 0 && sps == nil:
			sps, _ = video.ParseHEVCSPS(video.Unescape(u[2:]))
		case typ <= video.HEVCNALVCLMax:
			vcl |= 1 << layer
		}
		return nil
	})
	if err != nil {
		return nil, nil, 0, err
	}
	if codec != video.HEVC {
		return nil, nil, 0, fmt.Errorf("hevc: the stream is %s, not H.265", codec)
	}
	return vps, sps, vcl, nil
}

// Layers lists the layers of the H.265 stream of src: the base layer
// alone for a stream of one layer, and every layer its video parameter set
// describes for a multilayer stream (MV-HEVC, SHVC), the base layer first
// unless it is external to the stream (vps_base_layer_internal_flag 0).
func Layers(ctx context.Context, src io.ReaderAt, size int64) ([]Layer, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	vps, sps, vcl, err := streamHeaders(ctx, src, size)
	if err != nil {
		return nil, err
	}
	return layersOf(vps, sps, vcl)
}

// layersOf describes the layers of vps that have slices, by the bits of
// vcl, the base layer by sps when the VPS describes only it.
func layersOf(vps *video.HEVCVPS, sps *video.HEVCSPS, vcl uint64) ([]Layer, error) {
	base := func() (Layer, error) {
		if sps == nil {
			return Layer{}, errors.New("hevc: the stream has no sequence parameter set of its base layer")
		}
		return Layer{ID: 0, Kind: KindBase, ViewID: -1, DependencyID: -1, Width: sps.Width, Height: sps.Height,
			ChromaFormat: sps.ChromaFormatIDC, BitDepth: sps.BitDepthLuma, BitDepthChroma: sps.BitDepthChroma}, nil
	}
	if vps == nil || len(vps.Layers) < 2 {
		l, err := base()
		if err != nil {
			return nil, err
		}
		return []Layer{l}, nil
	}
	var out []Layer
	for i, vl := range vps.Layers {
		if i == 0 && !vps.BaseLayerInternal || vcl&(1<<vl.ID) == 0 {
			continue
		}
		var l Layer
		if i == 0 && sps != nil {
			l, _ = base()
		} else {
			if vl.RepFormat >= len(vps.RepFormats) {
				return nil, fmt.Errorf("hevc: layer %d has rep_format %d of %d", vl.ID, vl.RepFormat, len(vps.RepFormats))
			}
			r := vps.RepFormats[vl.RepFormat]
			sw, sh := 1, 1
			switch r.ChromaFormatIDC {
			case 1:
				sw, sh = 2, 2
			case 2:
				sw = 2
			}
			l = Layer{ID: vl.ID, Width: r.Width - sw*(r.ConfLeft+r.ConfRight), Height: r.Height - sh*(r.ConfTop+r.ConfBottom),
				ChromaFormat: r.ChromaFormatIDC, BitDepth: r.BitDepthLuma, BitDepthChroma: r.BitDepthChroma}
		}
		l.ID, l.RefLayers = vl.ID, slices.Clone(vl.RefLayers)
		l.ViewID, l.DependencyID = -1, -1
		if vps.ScalabilityMask&(1<<video.HEVCScalabilityView) != 0 {
			l.ViewID = vl.ViewID
		}
		if vps.ScalabilityMask&(1<<video.HEVCScalabilityDependency) != 0 {
			l.DependencyID = vl.Dimension[video.HEVCScalabilityDependency]
		}
		l.AuxID = vl.Dimension[video.HEVCScalabilityAux]
		out = append(out, l)
	}
	for i := range out {
		out[i].Kind = kindOf(vps, out, &out[i])
	}
	// Without pictures of layer 0, Decode gives those of the lowest
	// layer predicted from no other (video.Scan): it is the base.
	if vps.BaseLayerInternal && len(out) > 0 && out[0].ID != 0 {
		for i := range out {
			if len(out[i].RefLayers) == 0 {
				out[i].Kind = KindBase
				break
			}
		}
	}
	return out, nil
}

// kindOf is the kind of layer l of the layers ls of vps.
func kindOf(vps *video.HEVCVPS, ls []Layer, l *Layer) LayerKind {
	if l.ID == 0 {
		return KindBase
	}
	if l.AuxID > 0 {
		return KindAuxiliary
	}
	view := vps.Layer(l.ID).Dimension[video.HEVCScalabilityView]
	refs := l.RefLayers
	if len(refs) == 0 {
		refs = []int{vps.Layers[0].ID}
	}
	newView, larger := true, false
	for _, id := range refs {
		if vps.Layer(id).Dimension[video.HEVCScalabilityView] == view {
			newView = false
		}
		for _, r := range ls {
			if r.ID == id && r.Width*r.Height < l.Width*l.Height {
				larger = true
			}
		}
	}
	switch {
	case newView:
		return KindView
	case larger:
		return KindSpatial
	}
	return KindQuality
}

// errExternalBase refuses the pictures of a base layer that is outside
// the stream, and of the layers predicted from it (F.8.1.1).
var errExternalBase = fmt.Errorf("%w: a base layer outside the stream (vps_base_layer_internal_flag 0)",
	ErrUnsupported)

// LayerFrame is a decoded picture of one layer, as DecodeLayers gives it.
// Its Index is the frame of the base layer in the same access unit, the
// Index Decode gives that frame, or -1 when the access unit has no
// picture of the base layer that Decode outputs.
type LayerFrame struct {
	Frame
	// Layer is the picture's nuh_layer_id.
	Layer int
	// POC is its PicOrderCntVal.
	POC int64
}

// layerBudget bounds the samples DecodeLayers holds for all the layers
// together: what Decode may hold for one layer, the decoded picture
// buffer of the largest level (dpbSamples of a 4:4:4 picture of
// MaxSamples luma samples).
const layerBudget = 7 * 3 * MaxSamples

// DecodeLayers decodes the layers of the H.265 stream of src whose
// nuh_layer_id are in layers, and the layers they are predicted from, and
// gives fn the pictures of those asked for, in output order: the pictures
// of one access unit together, in increasing nuh_layer_id. A picture that
// is not decoded comes with Inter set, as Decode gives it. The pictures
// held for all the layers never take more than one layer at the largest
// level may (layerBudget); a stream that needs more is refused before
// anything is decoded, with ErrUnsupported.
func DecodeLayers(ctx context.Context, src io.ReaderAt, size int64, layers []int, fn func(*LayerFrame) error) error {
	return decodeLayers(ctx, src, size, layers, options{maxSamples: MaxSamples}, fn)
}

func decodeLayers(ctx context.Context, src io.ReaderAt, size int64, layers []int, opts options,
	fn func(*LayerFrame) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	vps, sps, vcl, err := streamHeaders(ctx, src, size)
	if err != nil {
		return err
	}
	all, err := layersOf(vps, sps, vcl)
	if err != nil {
		return err
	}
	byID := map[int]*Layer{}
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	// needed are the layers asked for and those they are predicted from.
	asked := map[int]bool{}
	needed := map[int]bool{}
	var need func(id int) error
	need = func(id int) error {
		if needed[id] {
			return nil
		}
		if id == 0 && vps != nil && !vps.BaseLayerInternal {
			return errExternalBase
		}
		l := byID[id]
		if l == nil {
			return fmt.Errorf("hevc: the stream has no layer %d", id)
		}
		needed[id] = true
		for _, r := range l.RefLayers {
			if err := need(r); err != nil {
				return err
			}
		}
		return nil
	}
	for _, id := range layers {
		if err := need(id); err != nil {
			return err
		}
		asked[id] = true
	}
	m := &multiDecoder{ctx: ctx, fn: fn, asked: asked, decs: map[int]*decoder{}, expect: map[int]map[int]bool{},
		got: map[int][]*LayerFrame{}, baseFrame: map[int]int{}}
	// base finds the frames Decode gives: of the base layer, or of the
	// lowest independent layer when the base layer has no pictures; none
	// when the base layer is outside the stream.
	if vps == nil || vps.BaseLayerInternal {
		if m.base, err = video.Scan(src, size); err != nil {
			return err
		}
		m.baseLayer = m.base.HEVCLayer
	}
	samples := 0
	for id := range needed {
		var s *video.Stream
		if m.base != nil && id == m.baseLayer {
			s = m.base
		} else if s, err = video.ScanHEVCLayer(src, size, id); err != nil {
			return err
		}
		if s.HEVC == nil {
			return fmt.Errorf("hevc: layer %d has no sequence parameter set that reads", id)
		}
		if err := supportedSPS(s.HEVC, opts.maxSamples); err != nil {
			return err
		}
		o := opts
		o.layer = id
		d := &decoder{ctx: ctx, scan: s, picIdx: -1, frames: map[int]*frameBuf{}, options: o}
		d.emit = m.emitter(id)
		d.refLayer = m.refLayer(d)
		d.layerParams = func(id int) *frameBuf {
			if r := m.decs[id]; r != nil {
				return r.last
			}
			return nil
		}
		m.decs[id] = d
		sp := s.HEVC
		n := sp.PicWidth * sp.PicHeight
		if sp.ChromaFormatIDC != 0 {
			n += 2 * n / (sp.SubWidthC * sp.SubHeightC)
		}
		// The decoded picture buffer of the layer, the picture decoded,
		// the copies of its pictures waiting for those of the other
		// layers of their access unit, and for each reference layer a
		// color mapped picture, a resampled one and the buffer it is
		// made in, of 32-bit samples.
		refs := 0
		if l := byID[id]; l != nil {
			refs = len(l.RefLayers)
		}
		samples += (sp.MaxDecPicBuffering[sp.MaxSubLayers-1] + 3 + 4*refs) * n
	}
	if samples > layerBudget {
		return fmt.Errorf("%w: the %d layers decoded together hold %d samples, above the %d of one layer",
			ErrUnsupported, len(needed), samples, layerBudget)
	}
	m.budget = layerBudget
	for id := range needed {
		m.ids = append(m.ids, id)
	}
	slices.Sort(m.ids)
	if _, err := video.EachUnit(src, size, m.unit); err != nil {
		return err
	}
	return m.finish()
}

// multiDecoder decodes several layers of a stream in one pass, a decoder
// for each, and gives their pictures out an access unit at a time.
type multiDecoder struct {
	ctx   context.Context
	fn    func(*LayerFrame) error
	asked map[int]bool
	decs  map[int]*decoder
	ids   []int // the layers decoded, in increasing nuh_layer_id
	// au counts the access units, and lastLayer is the nuh_layer_id of
	// the last picture begun: a picture of a layer no higher starts the
	// next access unit (F.7.4.2.4.4).
	au, lastLayer int
	lastAU        int
	// base is the scan of the layer of DecodeVideo's frames, baseLayer
	// its nuh_layer_id, and basePic counts its pictures begun.
	base      *video.Stream
	baseLayer int
	basePic   int
	// baseFrame is the frame of the base layer in each access unit.
	baseFrame map[int]int
	// expect holds, by access unit, the layers asked for whose picture in
	// it is output; got the pictures output, copied, waiting for the
	// others; order the access units in the order their first picture
	// came out.
	expect map[int]map[int]bool
	got    map[int][]*LayerFrame
	order  []int
	held   int // the samples of the pictures in got
	budget int
	err    error
}

// unit gives NAL unit u to the decoder of each layer.
func (m *multiDecoder) unit(u []byte) error {
	if len(u) >= 3 && u[0]&0x80 == 0 {
		typ := int(u[0] >> 1 & 0x3F)
		layer := int(u[0]&1)<<5 | int(u[1]>>3)
		if layer == 63 {
			return nil // reserved, ignored (F.7.4.2.2)
		}
		if typ <= video.HEVCNALVCLMax && u[2]&0x80 != 0 { // first_slice_segment_in_pic_flag
			if layer <= m.lastLayer {
				m.au++
			}
			m.lastLayer = layer
			// The pictures of the lower layers of the access unit are
			// complete, those of this one are predicted from them; at a
			// new access unit, all are.
			newAU := m.au != m.lastAU
			m.lastAU = m.au
			for _, id := range m.ids {
				if id < layer || newAU {
					if err := m.decs[id].endPicture(); err != nil {
						return err
					}
				}
			}
			if m.base != nil && layer == m.baseLayer {
				if m.basePic < len(m.base.Pictures) {
					if fi := m.base.Pictures[m.basePic].Frame; fi >= 0 && !m.base.Pictures[m.basePic].NoOutput {
						m.baseFrame[m.au] = fi
					}
				}
				m.basePic++
			}
		}
	}
	for _, id := range m.ids {
		d := m.decs[id]
		d.au = m.au
		before := d.picIdx
		if err := d.unit(u); err != nil {
			return err
		}
		if m.err != nil {
			return m.err
		}
		if d.picIdx != before && m.asked[id] && d.picIdx < len(d.scan.Pictures) {
			if sp := d.scan.Pictures[d.picIdx]; sp.Frame >= 0 && !sp.NoOutput {
				if m.expect[m.au] == nil {
					m.expect[m.au] = map[int]bool{}
				}
				m.expect[m.au][id] = true
			}
		}
	}
	return m.flush(false)
}

// refLayer gives the decoder d the pictures of its reference layers in
// the access unit it decodes.
func (m *multiDecoder) refLayer(d *decoder) func(id int) *frameBuf {
	return func(id int) *frameBuf {
		r := m.decs[id]
		if r == nil || r.last == nil || r.last.au != d.au || r.last.broken {
			return nil
		}
		return r.last
	}
}

// emitter is the emit of the decoder of layer id: its pictures, copied,
// wait for those of the other layers of their access unit.
func (m *multiDecoder) emitter(id int) func(*Frame) error {
	return func(f *Frame) error {
		if !m.asked[id] {
			return nil
		}
		lf := &LayerFrame{Frame: *f, Layer: id, POC: f.poc}
		if f.Inter == nil {
			lf.Y, lf.Cb, lf.Cr = copyPlane(f.Y, f.YStride, f.Width, f.Height), nil, nil
			lf.YStride = f.Width
			if f.ChromaFormat != 0 {
				cw, ch := f.Width, f.Height
				switch f.ChromaFormat {
				case 1:
					cw, ch = (f.Width+1)/2, (f.Height+1)/2
				case 2:
					cw = (f.Width + 1) / 2
				}
				lf.Cb, lf.Cr = copyPlane(f.Cb, f.CStride, cw, ch), copyPlane(f.Cr, f.CStride, cw, ch)
				lf.CStride = cw
			}
			m.held += len(lf.Y) + len(lf.Cb) + len(lf.Cr)
			if m.held > m.budget {
				return fmt.Errorf("%w: the pictures waiting for the other layers hold more than %d samples",
					ErrUnsupported, m.budget)
			}
		}
		if _, ok := m.got[f.au]; !ok {
			m.order = append(m.order, f.au)
		}
		m.got[f.au] = append(m.got[f.au], lf)
		return nil
	}
}

// copyPlane copies the w by h samples of a plane of rows stride apart.
func copyPlane(p []uint16, stride, w, h int) []uint16 {
	out := make([]uint16, w*h)
	for y := range h {
		copy(out[y*w:(y+1)*w], p[y*stride:y*stride+w])
	}
	return out
}

// flush gives fn the access units whose pictures have all come out, in
// order; at the end of the stream, all of them.
func (m *multiDecoder) flush(end bool) error {
	for len(m.order) > 0 {
		au := m.order[0]
		got := m.got[au]
		if !end {
			if au >= m.au {
				return nil // the access unit is still being decoded
			}
			for id := range m.expect[au] {
				if !slices.ContainsFunc(got, func(f *LayerFrame) bool { return f.Layer == id }) {
					return nil
				}
			}
		}
		slices.SortFunc(got, func(a, b *LayerFrame) int { return a.Layer - b.Layer })
		base, ok := m.baseFrame[au]
		if !ok {
			base = -1
		}
		for _, f := range got {
			f.Index = base
			if err := m.fn(f); err != nil {
				m.err = err
				return err
			}
			m.held -= len(f.Y) + len(f.Cb) + len(f.Cr)
		}
		delete(m.got, au)
		delete(m.expect, au)
		m.order = m.order[1:]
	}
	return nil
}

// finish ends the stream for every layer, and gives out what waits.
func (m *multiDecoder) finish() error {
	for _, id := range m.ids {
		if err := m.decs[id].finish(); err != nil {
			return err
		}
	}
	return m.flush(true)
}

// resampled is the inter-layer reference picture of the i-th active
// reference layer of the current picture, of sps, resampled from f by r.
func (d *decoder) resampled(i int, f *frameBuf, r *resampling, sps *video.HEVCSPS, motion bool) *frameBuf {
	for len(d.ilrp) <= i {
		d.ilrp = append(d.ilrp, &frameBuf{pic: &refpic.Picture[uint16]{}})
	}
	dst := d.ilrp[i]
	p := dst.pic
	plane := func(pl *refpic.Plane[uint16], w, h int) {
		pl.Pix = resize(pl.Pix, w*h)
		pl.Width, pl.Height, pl.Stride = w, h, w
	}
	plane(&p.Y, sps.PicWidth, sps.PicHeight)
	if sps.ChromaFormatIDC != 0 {
		plane(&p.Cb, sps.PicWidth/sps.SubWidthC, sps.PicHeight/sps.SubHeightC)
		plane(&p.Cr, sps.PicWidth/sps.SubWidthC, sps.PicHeight/sps.SubHeightC)
	}
	p.POC, p.Marking = f.pic.POC, refpic.LongTerm
	dst.index, dst.typ, dst.sps, dst.broken, dst.au, dst.layer = -1, f.typ, sps, false, f.au, f.layer
	dst.y, dst.cb, dst.cr, dst.yStride, dst.cStride = p.Y.Pix, p.Cb.Pix, p.Cr.Pix, p.Y.Stride, p.Cb.Stride
	d.resampleTmp = r.resample(dst, f, sps, motion, d.resampleTmp)
	return dst
}

// interLayerRefs sets RefPicSetInterLayer0 and RefPicSetInterLayer1 of
// the picture of slice h (F.8.1.4, F.8.3.4): the pictures of its active
// reference layers in the access unit. A picture that is not there, or
// not decoded, is nil, and the slices that use it are not decoded. A
// picture of a reference layer of another size, offsets, phases or bit
// depth is resampled (H.8.1.4), after the color mapping of color gamut
// scalability when the PPS has it for the layer (H.8.1.4.3); a reference
// layer of another chroma format is refused.
//
// The two refusals stand because no reference decoder decodes them, so
// nothing could check a decoding of them. The H.265.1 conformance
// streams have neither. SHM-12.4 cannot make one or decode one:
//   - Its encoder takes one chroma format for every layer
//     (TAppEncCfg.cpp, the layer loop of parseCfg).
//   - Its decoder resamples only for a change of size, offsets, phase,
//     bit depth or color mapping, never for a change of chroma format
//     (TDecTop::xSetRequireResamplingFlag).
//   - It scales chroma positions by the luma scale factors
//     (TComUpsampleFilter::upsampleBasePic).
//   - Its color mapping walks the chroma planes on a 4:2:0 grid for any
//     format (TCom3DAsymLUT::colorMapping). It accepts color gamut
//     scalability in 4:4:4, but writes only the top-left quarter of the
//     chroma.
func (d *decoder) interLayerRefs(h *video.HEVCSlice) error {
	d.rps.il0, d.rps.il1 = d.rps.il0[:0], d.rps.il1[:0]
	if len(h.RefLayers) == 0 {
		return nil
	}
	if d.refLayer == nil || d.vps == nil {
		return fmt.Errorf("%w: inter-layer prediction from layer %d", ErrUnsupported, h.RefLayers[0])
	}
	cm := h.PPS.ColorMappingTable
	if h.PPS.ColorMapping && cm == nil {
		return errors.New("hevc: a color mapping table that does not read")
	}
	cur := d.vps.Layer(d.layer)
	v0 := d.vps.Layers[0].ViewID
	for i, id := range h.RefLayers {
		var o *video.HEVCRefLocOffsets
		for k := range h.PPS.RefLocOffsets {
			if h.PPS.RefLocOffsets[k].LayerID == id {
				o = &h.PPS.RefLocOffsets[k]
			}
		}
		f := d.refLayer(id)
		if f != nil {
			a, b := f.sps, h.SPS
			if cm != nil && slices.Contains(cm.RefLayers, id) {
				if a.ChromaFormatIDC != 1 {
					return fmt.Errorf("%w: color gamut scalability of chroma format %d", ErrUnsupported,
						a.ChromaFormatIDC)
				}
				if cm.InputDepthY != a.BitDepthLuma || cm.InputDepthC != a.BitDepthChroma ||
					cm.OutputDepthY > b.BitDepthLuma || cm.OutputDepthC > b.BitDepthChroma {
					return fmt.Errorf("hevc: a color mapping table of %d and %d bits for layer %d of %d and %d",
						cm.InputDepthY, cm.InputDepthC, id, a.BitDepthLuma, a.BitDepthChroma)
				}
				f = d.colorMapped(i, f, cm)
				a = f.sps
			}
			if a.ChromaFormatIDC != b.ChromaFormatIDC {
				return fmt.Errorf("%w: inter-layer prediction from layer %d of chroma format %d into %d",
					ErrUnsupported, id, a.ChromaFormatIDC, b.ChromaFormatIDC)
			}
			r := newResampling(a, b, o)
			if !r.equal || !r.sameDepth {
				if !r.valid(a, b) || a.BitDepthLuma > b.BitDepthLuma || a.ChromaFormatIDC != 0 && a.BitDepthChroma > b.BitDepthChroma {
					return fmt.Errorf("hevc: layer %d is resampled from layer %d by windows or bit depths H.7.4.3.3.4 "+
						"does not allow", d.layer, id)
				}
				motion := false
				if k := slices.Index(cur.RefLayers, id); k >= 0 && k < len(cur.MotionPred) {
					motion = cur.MotionPred[k]
				}
				f = d.resampled(i, f, &r, b, motion)
			}
		}
		vr := d.vps.Layer(id).ViewID
		if vc := cur.ViewID; vc <= v0 && vc <= vr || vc >= v0 && vc >= vr {
			d.rps.il0 = append(d.rps.il0, f)
		} else {
			d.rps.il1 = append(d.rps.il1, f)
		}
	}
	return nil
}
