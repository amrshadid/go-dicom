package h264

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/amrshadid/go-dicom/internal/video"
)

// Layer describes one view of a stream, as Layers lists it: the base view
// alone for a stream of one view, and every view of an MVC stream
// (Annex H) that has slices.
type Layer struct {
	// ID is the view order index, VOIdx: 0 for the base view.
	ID int
	// ViewID is view_id, -1 for a stream of one view.
	ViewID int
	// RefLayers are the IDs of the views it is predicted from directly,
	// by its anchor pictures or its others (H.7.4.2.1.4).
	RefLayers []int
	// Width and Height are the size of its pictures after cropping;
	// ChromaFormat and BitDepth, BitDepthChroma their sampling.
	Width, Height                          int
	ChromaFormat, BitDepth, BitDepthChroma int
}

// LayerFrame is a picture of one view, as DecodeLayers gives it. Its Index
// is the Index Decode gives the frame of the base view in the same access
// unit, or -1 when that access unit has no frame of the base view.
type LayerFrame struct {
	Frame
	// Layer is the picture's VOIdx.
	Layer int
	// POC is its PicOrderCnt: of the frame, or of the field pair, the
	// smaller of its fields' (8.2.1).
	POC int64
}

// mvcHeaders reads the stream's first SPS, its first subset SPS with an
// MVC extension, and the view_ids that have coded slice extensions.
func mvcHeaders(ctx context.Context, src io.ReaderAt, size int64) (*video.AVCSPS, *video.AVCSPS, map[int]bool, error) {
	var sps, subset *video.AVCSPS
	views := map[int]bool{}
	n := 0
	codec, err := video.EachUnit(src, size, func(u []byte) error {
		if n++; n&255 == 1 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if len(u) < 1 {
			return nil
		}
		switch int(u[0] & 0x1F) {
		case video.AVCNALSPS:
			if sps == nil {
				sps, _ = video.ParseAVCSPS(video.Unescape(u[1:]))
			}
		case avcNALSubsetSPS:
			if subset == nil {
				if s, err := video.ParseAVCSubsetSPS(video.Unescape(u[1:])); err == nil && s.MVC != nil {
					subset = s
				}
			}
		case avcNALSliceExt:
			if m, ok := video.ParseAVCMVCHeader(u); ok {
				views[m.ViewID] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if codec != video.AVC {
		return nil, nil, nil, fmt.Errorf("h264: the stream is %s, not H.264", codec)
	}
	if sps == nil {
		return nil, nil, nil, fmt.Errorf("h264: the stream has no sequence parameter set that reads")
	}
	return sps, subset, views, nil
}

// avcNALSubsetSPS and avcNALSliceExt are nal_unit_type 15 and 20 (Table
// 7-1): a subset SPS, and a coded slice of a non-base view.
const (
	avcNALSubsetSPS = 15
	avcNALSliceExt  = 20
)

// Layers lists the views of the H.264 stream of src: the base view first,
// then the other views of an MVC stream that have slices, by VOIdx.
func Layers(ctx context.Context, src io.ReaderAt, size int64) ([]Layer, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sps, subset, views, err := mvcHeaders(ctx, src, size)
	if err != nil {
		return nil, err
	}
	return layersOf(sps, subset, views), nil
}

// layersOf describes the base view by sps, and the views of subset's MVC
// extension whose view_id is in views by subset.
func layersOf(sps, subset *video.AVCSPS, views map[int]bool) []Layer {
	layer := func(id, viewID int, s *video.AVCSPS) Layer {
		return Layer{ID: id, ViewID: viewID, Width: s.Width, Height: s.Height, ChromaFormat: s.ChromaFormatIDC,
			BitDepth: s.BitDepthLuma, BitDepthChroma: s.BitDepthChroma}
	}
	if subset == nil {
		return []Layer{layer(0, -1, sps)}
	}
	m := subset.MVC
	out := []Layer{layer(0, m.ViewIDs[0], sps)}
	for i := 1; i < len(m.ViewIDs); i++ {
		if !views[m.ViewIDs[i]] {
			continue
		}
		l := layer(i, m.ViewIDs[i], subset)
		for _, refs := range [][2][]int{m.AnchorRefs[i], m.NonAnchorRefs[i]} {
			for _, list := range refs {
				for _, v := range list {
					if j := m.VOIdx(v); j >= 0 && !slices.Contains(l.RefLayers, j) {
						l.RefLayers = append(l.RefLayers, j)
					}
				}
			}
		}
		slices.Sort(l.RefLayers)
		out = append(out, l)
	}
	return out
}

// DecodeLayers decodes the views of the H.264 stream of src whose VOIdx
// are in layers, and gives fn their pictures in output order: the
// pictures of one access unit together, in increasing VOIdx. The base
// view's pictures are Decode's frames; another view's are decoded as
// Decode decodes a stream, its inter frames that are not decoded with
// Inter set, and with inter-view prediction from the views it lists
// (H.8), which are decoded too. The pictures held for all the views asked
// for and those they are predicted from never take more than Decode may
// hold for one view at the largest level; a stream that needs more is
// refused before anything is decoded, with ErrUnsupported.
func DecodeLayers(ctx context.Context, src io.ReaderAt, size int64, layers []int, fn func(*LayerFrame) error) error {
	return decodeLayers(ctx, src, size, layers, options{maxSamples: MaxSamples}, fn)
}

func decodeLayers(ctx context.Context, src io.ReaderAt, size int64, layers []int, opts options,
	fn func(*LayerFrame) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	sps, subset, views, err := mvcHeaders(ctx, src, size)
	if err != nil {
		return err
	}
	all := layersOf(sps, subset, views)
	byID := map[int]*Layer{}
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	asked, needed := map[int]bool{}, map[int]bool{}
	var need func(id int) error
	need = func(id int) error {
		if needed[id] {
			return nil
		}
		l := byID[id]
		if l == nil {
			return fmt.Errorf("h264: the stream has no view of VOIdx %d", id)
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
	if len(asked) == 0 {
		return nil
	}
	// The memory bound, before anything is decoded: the decoded picture
	// buffer of each view, the picture decoded, and those waiting for the
	// other views of their access unit.
	var spss []*video.AVCSPS
	for id := range needed {
		s := sps
		if id > 0 {
			s = subset
		}
		if err := supported(s, opts.maxSamples); err != nil {
			return err
		}
		spss = append(spss, s)
	}
	if budget := maxDpbSamples(opts.maxSamples); !viewsWithin(spss, budget) {
		return fmt.Errorf("%w: the %d views decoded together hold more than the %d samples of one view",
			ErrUnsupported, len(needed), budget)
	}
	base, err := video.Scan(src, size)
	if err != nil {
		return err
	}
	n := 1
	if subset != nil {
		n = len(subset.MVC.ViewIDs)
	}
	decs := make([]*decoder, n)
	g := &grouper{fn: fn, want: make([]int, len(base.Frames)+1), got: make([][]*LayerFrame, len(base.Frames)+1)}
	serial := new(int64)
	for _, id := range slices.Sorted(maps.Keys(needed)) {
		s, viewID := base, -1
		if subset != nil {
			viewID = subset.MVC.ViewIDs[id]
		}
		if id > 0 {
			if s, err = video.ScanAVCView(src, size, viewID); err != nil {
				return err
			}
		}
		var slots []int
		if asked[id] {
			slots = g.slotsOf(base, s, id)
		}
		d := newDecoder(ctx, s, g.emitter(s, id, slots))
		d.options = opts
		if subset != nil {
			d.view = &view{voIdx: id, id: viewID, mvc: subset.MVC, all: decs, base: base, serial: serial}
		}
		decs[id] = d
	}
	if _, err := video.EachUnit(src, size, func(u []byte) error {
		for _, d := range decs {
			if d != nil {
				if err := d.unit(u); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, d := range decs {
		if d != nil {
			if err := d.finish(); err != nil {
				return err
			}
		}
	}
	return g.flush()
}

// grouper gives the pictures of the views in access units: each picture
// has a slot, the frame of the base view of its access unit, and a slot's
// pictures go out together once all have come and the slots before have
// gone. A picture that cannot go out when it comes is copied, as its
// planes are the decoder's.
type grouper struct {
	fn   func(*LayerFrame) error
	want []int // the pictures of each slot
	got  [][]*LayerFrame
	next int
}

// slotsOf is the slot of each frame of view id, whose scan is s, and
// counts them in. A frame of another view than the base whose access unit
// has no output frame of the base view goes with the frame before it, or
// after the last when none is.
func (g *grouper) slotsOf(base, s *video.Stream, id int) []int {
	slots := make([]int, len(s.Frames))
	slot := len(base.Frames)
	for fi, f := range s.Frames {
		if id == 0 {
			slot = fi
		} else if a := accessUnitFrame(base, s.Pictures[f.Pictures[0]].Pos); a >= 0 {
			slot = a
		}
		slots[fi] = slot
		g.want[slot]++
	}
	return slots
}

// emitter is the callback of the decoder of view id, whose scan is s and
// whose frames go in slots; nil slots for a view decoded only for the
// views that predict from it.
func (g *grouper) emitter(s *video.Stream, id int, slots []int) func(*Frame) error {
	return func(f *Frame) error {
		if slots == nil || f.Index < 0 || f.Index >= len(slots) {
			return nil
		}
		slot := slots[f.Index]
		lf := &LayerFrame{Frame: *f, Layer: id, POC: framePOC(s, s.Frames[f.Index])}
		if id > 0 {
			lf.Index = -1
			if slot < len(g.want)-1 {
				lf.Index = slot
			}
		}
		if slot == g.next && len(g.got[slot])+1 == g.want[slot] {
			g.got[slot] = append(g.got[slot], lf)
			return g.drain()
		}
		g.got[slot] = append(g.got[slot], lf.clone())
		return nil
	}
}

// clone copies f's planes.
func (f *LayerFrame) clone() *LayerFrame {
	c := *f
	c.Y, c.Cb, c.Cr = slices.Clone(f.Y), slices.Clone(f.Cb), slices.Clone(f.Cr)
	return &c
}

// drain gives fn the slots that are whole, in order.
func (g *grouper) drain() error {
	for g.next < len(g.want) && len(g.got[g.next]) >= g.want[g.next] {
		if err := g.give(g.next); err != nil {
			return err
		}
		g.next++
	}
	return nil
}

// give gives fn slot i's pictures in increasing VOIdx.
func (g *grouper) give(i int) error {
	ps := g.got[i]
	slices.SortStableFunc(ps, func(a, b *LayerFrame) int { return a.Layer - b.Layer })
	g.got[i] = nil
	for _, p := range ps {
		if err := g.fn(p); err != nil {
			return err
		}
	}
	return nil
}

// flush gives fn what is left once the stream ends: the slots some of
// whose pictures never came, in order.
func (g *grouper) flush() error {
	for ; g.next < len(g.want); g.next++ {
		if err := g.give(g.next); err != nil {
			return err
		}
	}
	return nil
}

// accessUnitFrame is the frame of the base view whose access unit holds
// the unit at pos: that of the last picture of the base view at or before
// it (H.7.4.1.2.3; in MP4 a sample holds the access unit, and pos is its
// index), -1 when there is none or it is not output.
func accessUnitFrame(base *video.Stream, pos int64) int {
	i := accessUnit(base, pos)
	if i < 0 {
		return -1
	}
	return base.Pictures[i].Frame
}

// framePOC is PicOrderCnt of frame f of s: the smaller order count of its
// pictures (8.2.1).
func framePOC(s *video.Stream, f video.Frame) int64 {
	poc := s.Pictures[f.Pictures[0]].Order
	for _, i := range f.Pictures[1:] {
		poc = min(poc, s.Pictures[i].Order)
	}
	return poc
}

// viewsWithin reports whether the views of views, decoded together, hold
// at most budget samples: for each, its decoded picture buffer, the
// picture decoded and those waiting for the other views of their access
// unit. The sum is 64-bit and stops once past budget: one view is up to
// about 2^31 samples, and an MVC stream may have 1024 views, which would
// wrap an int of 32 bits and pass the check.
func viewsWithin(views []*video.AVCSPS, budget int) bool {
	var total int64
	for _, s := range views {
		n := int64(s.CodedWidth) * int64(s.CodedHeight)
		if s.ChromaFormatIDC != 0 {
			n += 2 * n / int64(s.SubWidthC*s.SubHeightC)
		}
		if total += int64(dpbFrames(s)+3) * n; total > int64(budget) {
			return false
		}
	}
	return true
}
