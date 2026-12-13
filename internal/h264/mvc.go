package h264

import (
	"fmt"
	"slices"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// The decoding of the views of an MVC stream (H.264 Annex H). Each view is
// decoded by a decoder of its own: its pictures, its decoded picture
// buffer, its frame_num and its reference marking are the view's (H.8.2,
// H.8.3), as for a stream of one view. A view other than the base is read
// from the coded slice extensions (nal_unit_type 20) with its view_id and
// from the subset sequence parameter sets; its picture parameter sets are
// the stream's, read against those. What a view adds is inter-view
// prediction: the reference lists of its slices end with the pictures of
// the same access unit of the views its subset SPS lists for it (H.8.2.1),
// which a reference list modification can move (H.8.2.2.3). The pictures
// of an access unit come in increasing view order index, so the pictures
// a view predicts from are whole, and deblocked, before its first slice.

// view is a decoder's place among the views of an MVC stream.
type view struct {
	voIdx, id int
	mvc       *video.AVCMVC
	// all are the decoders of the stream's views, by VOIdx; nil for a
	// view that is not decoded.
	all []*decoder
	// base is the scan of the base view, which tells the access units
	// apart.
	base *video.Stream
	// serial counts the pictures of all the views, so that the serial of
	// a picture tells it from those of the other views as well: an
	// inter-view reference is told from the view's own pictures by it.
	serial *int64
	// hdr is the MVC NAL unit header of the current picture's first
	// slice, pending that of the slice being read: of the coded slice
	// extension, or of the prefix NAL unit before a base view slice;
	// prefix is the header of the last prefix NAL unit.
	hdr, pending video.AVCMVCHeader
	prefix       *video.AVCMVCHeader

	// The last picture this view decoded, for the views that predict
	// from it: the frame, whether it is a field and which, its access
	// unit (the index of its base view picture) and its inter_view_flag.
	last                 *refpic.Picture[uint16]
	lastField, lastBot   bool
	lastAU               int
	lastInterView, valid bool
}

// avcNALPrefix is nal_unit_type 14, the prefix NAL unit of a base view
// slice.
const avcNALPrefix = 14

// nonBase reports whether v is a view other than the base view.
func (v *view) nonBase() bool { return v != nil && v.voIdx > 0 }

// defaultHdr is the MVC header of a base view slice without a prefix NAL
// unit: inter_view_flag is inferred 1, anchor_pic_flag 0 (H.7.4.1.1).
var defaultHdr = video.AVCMVCHeader{InterView: true}

// accessUnit is the access unit of the picture at pos of a view's scan:
// the index of the base view's last picture at or before it, -1 when
// there is none. In MP4 a sample holds the access unit, and pos is the
// sample's index for all its views.
func accessUnit(base *video.Stream, pos int64) int {
	i, _ := slices.BinarySearchFunc(base.Pictures, pos+1, func(p video.Picture, pos int64) int {
		switch {
		case p.Pos < pos:
			return -1
		case p.Pos > pos:
			return 1
		}
		return 0
	})
	return i - 1
}

// refViews are the view_ids the current picture of v predicts from in
// list x: anchor_ref_lX or non_anchor_ref_lX of its VOIdx (H.7.4.2.1.4).
func (v *view) refViews(x int) []int {
	if v.hdr.Anchor {
		return v.mvc.AnchorRefs[v.voIdx][x]
	}
	return v.mvc.NonAnchorRefs[v.voIdx][x]
}

// finishRefs ends the pictures of the views v predicts from, so that they
// are whole and deblocked before v's picture of the same access unit
// predicts from them.
func (d *decoder) finishRefs() error {
	v := d.view
	for x := range 2 {
		for _, id := range v.refViews(x) {
			if j := v.mvc.VOIdx(id); j >= 0 && j < len(v.all) && v.all[j] != nil && j != v.voIdx {
				if err := v.all[j].endPicture(); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// keepLast records pic, the picture d just ended, for the views that
// predict from it.
func (d *decoder) keepLast(pic *refpic.Picture[uint16], h *video.AVCSlice) {
	v := d.view
	pos := d.scan.Pictures[d.picIdx].Pos
	v.last, v.lastField, v.lastBot = pic, h.FieldPic, h.Bottom
	v.lastAU, v.lastInterView, v.valid = accessUnit(v.base, pos), v.hdr.InterView, true
}

// interView appends to the initial list x of slice h the pictures of the
// current access unit of the views it predicts from, in the order the
// subset SPS lists them (H.8.2.1): those that are decoded, coded with
// inter_view_flag and of the same structure, a frame for a frame and the
// field of the same parity for a field.
func (d *decoder) interView(h *video.AVCSlice, x int, l []refEntry) []refEntry {
	v := d.view
	au := accessUnit(v.base, d.scan.Pictures[d.picIdx].Pos)
	for _, id := range v.refViews(x) {
		j := v.mvc.VOIdx(id)
		if j < 0 || j >= len(v.all) || v.all[j] == nil || j == v.voIdx {
			continue
		}
		r := v.all[j].view
		if !r.valid || r.last == nil || r.lastAU != au || !r.lastInterView || r.lastField != h.FieldPic ||
			h.FieldPic && r.lastBot != h.Bottom {
			continue
		}
		e := frameEntry(r.last)
		if h.FieldPic {
			e = fieldEntry(r.last, boolInt(h.Bottom))
		}
		e.view = true
		l = append(l, e)
	}
	return l
}

// interViewPic is the inter-view reference of list x of slice h that a
// reference list modification names (H.8.2.2.3): the one at index idx of
// the views the slice predicts from, nil when it is not there.
func (d *decoder) interViewPic(h *video.AVCSlice, x, idx int) (refEntry, bool) {
	refs := d.view.refViews(x)
	if idx < 0 || idx >= len(refs) {
		return refEntry{}, false
	}
	for _, e := range d.interView(h, x, nil) {
		if j := d.viewOf(e.pic); j >= 0 && d.view.mvc.ViewIDs[j] == refs[idx] {
			return e, true
		}
	}
	return refEntry{}, false
}

// viewOf is the VOIdx of the view whose last picture is pic, -1 if none.
func (d *decoder) viewOf(pic *refpic.Picture[uint16]) int {
	for j, o := range d.view.all {
		if o != nil && o.view.last == pic {
			return j
		}
	}
	return -1
}

// nextSerial gives the next picture its serial.
func (d *decoder) nextSerial() {
	if d.view != nil && d.view.serial != nil {
		*d.view.serial++
		d.serial = *d.view.serial
		return
	}
	d.serial++
}

// unchecked refuses a B slice whose lists hold an inter-view reference
// when its prediction depends on how such a reference is marked or on its
// PicOrderCnt, which equals the current picture's: temporal direct
// (8.4.1.2.3) and implicit weights (8.4.2.3.1). The reference decoder
// does not treat an inter-view reference as a short-term picture of the
// view (it does not for colZeroFlag), and no conformance stream codes
// either case, so no output can be checked.
func unchecked(h *video.AVCSlice, lists [2][]refEntry) error {
	if h.SliceType != sliceB || h.DirectSpatialMVPred && h.PPS.WeightedBipredIDC != 2 {
		return nil
	}
	for _, l := range lists {
		for _, e := range l {
			if e.view {
				return fmt.Errorf("%w: a B slice with an inter-view reference and temporal direct prediction or implicit weights",
					ErrUnsupported)
			}
		}
	}
	return nil
}
