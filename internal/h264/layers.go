package h264

import (
	"context"
	"fmt"
	"io"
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
	// Err is set for a picture of a non-base view, which is not decoded
	// (errViewNotDecoded); its samples are then nil.
	Err error
}

// errViewNotDecoded is the Err of every picture of a non-base view: no
// decoder this package may be checked against decodes those views (the
// JVT publishes no reference output for its MVC streams), so none is
// given as decoded.
var errViewNotDecoded = fmt.Errorf("%w: a view of an MVC stream other than its base view, %s",
	ErrUnsupported, noOracle)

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
// view's pictures are Decode's frames. A picture of another view comes
// with Err set, errViewNotDecoded, and no samples. The pictures held for
// all the views asked for and those they are predicted from never take
// more than Decode may hold for one view at the largest level; a stream
// that needs more is refused before anything is decoded, with
// ErrUnsupported.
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
	samples := 0
	for id := range needed {
		s := sps
		if id > 0 {
			s = subset
		}
		if err := supported(s, opts.maxSamples); err != nil {
			return err
		}
		n := s.CodedWidth * s.CodedHeight
		if s.ChromaFormatIDC != 0 {
			n += 2 * n / (s.SubWidthC * s.SubHeightC)
		}
		samples += (dpbFrames(s) + 3) * n
	}
	if budget := maxDpbSamples(opts.maxSamples); samples > budget {
		return fmt.Errorf("%w: the %d views decoded together hold %d samples, above the %d of one view",
			ErrUnsupported, len(needed), samples, budget)
	}
	base, err := video.Scan(src, size)
	if err != nil {
		return err
	}
	// others holds, by frame of the base view, the frames of the other
	// views asked for in the same access unit, in increasing VOIdx.
	others := make([][]*LayerFrame, len(base.Frames)+1)
	ids := make([]int, 0, len(asked))
	for id := range asked {
		if id > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		vs, err := video.ScanAVCView(src, size, subset.MVC.ViewIDs[id])
		if err != nil {
			return err
		}
		// A picture whose access unit has no output frame of the base view
		// goes with the frame before it, or after the last when none is.
		slot := len(base.Frames)
		for _, f := range vs.Frames {
			p := vs.Pictures[f.Pictures[0]]
			idx := accessUnitFrame(base, p.Pos)
			if idx >= 0 {
				slot = idx
			}
			others[slot] = append(others[slot], &LayerFrame{Frame: Frame{Index: idx}, Layer: id,
				POC: framePOC(vs, f), Err: errViewNotDecoded})
		}
	}
	give := func(fi int) error {
		for _, o := range others[fi] {
			if err := fn(o); err != nil {
				return err
			}
		}
		return nil
	}
	if asked[0] {
		err = decode(ctx, src, size, opts, func(f *Frame) error {
			lf := &LayerFrame{Frame: *f, Layer: 0}
			if f.Index >= 0 && f.Index < len(base.Frames) {
				lf.POC = framePOC(base, base.Frames[f.Index])
			}
			if err := fn(lf); err != nil {
				return err
			}
			if f.Index < 0 || f.Index >= len(base.Frames) {
				return nil
			}
			return give(f.Index)
		})
	} else {
		for fi := range base.Frames {
			if err = ctx.Err(); err != nil {
				break
			}
			if err = give(fi); err != nil {
				break
			}
		}
	}
	if err != nil {
		return err
	}
	return give(len(base.Frames))
}

// accessUnitFrame is the frame of the base view whose access unit holds
// the unit at pos: that of the last picture of the base view at or before
// it (H.7.4.1.2.3; in MP4 a sample holds the access unit, and pos is its
// index), -1 when there is none or it is not output.
func accessUnitFrame(base *video.Stream, pos int64) int {
	i, _ := slices.BinarySearchFunc(base.Pictures, pos+1, func(p video.Picture, pos int64) int {
		switch {
		case p.Pos < pos:
			return -1
		case p.Pos > pos:
			return 1
		}
		return 0
	})
	if i == 0 {
		return -1
	}
	return base.Pictures[i-1].Frame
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
