package video

import (
	"fmt"
	"io"
)

// AVCMVC is what this package reads of seq_parameter_set_mvc_extension()
// (H.264 H.7.3.2.1.4): the views of a multiview stream, in view order
// index (VOIdx) order, and the views each is predicted from.
type AVCMVC struct {
	// ViewIDs are view_id[i] for VOIdx i; VOIdx 0 is the base view.
	ViewIDs []int
	// AnchorRefs and NonAnchorRefs are, for VOIdx i, the view_id of the
	// views its anchor and its other pictures are predicted from, in
	// RefPicList0 ([0]) and RefPicList1 ([1]); none for the base view.
	AnchorRefs, NonAnchorRefs [][2][]int
}

// VOIdx is the view order index of view viewID, -1 when it is not one of
// the views.
func (m *AVCMVC) VOIdx(viewID int) int {
	for i, v := range m.ViewIDs {
		if v == viewID {
			return i
		}
	}
	return -1
}

// avcMaxViews bounds num_views_minus1 + 1 (H.7.4.2.1.4: 0..1023).
const avcMaxViews = 1024

// ParseAVCSubsetSPS reads a subset sequence parameter set (nal_unit_type
// 15, H.7.3.2.1.3) from its RBSP: the SPS of the non-base views of an MVC
// stream (profile_idc 118, 128 or 134), with their MVC extension in MVC.
// The extension of SVC (83, 86) is not read: MVC is nil for it.
func ParseAVCSubsetSPS(rbsp []byte) (*AVCSPS, error) {
	s, b, err := parseAVCSPSData(rbsp)
	if err != nil {
		return nil, err
	}
	switch s.ProfileIDC {
	case 118, 128, 134:
	default:
		return s, nil
	}
	if !b.flag() { // bit_equal_to_one
		return nil, fmt.Errorf("H.264 subset sequence parameter set: bit_equal_to_one is 0")
	}
	m := &AVCMVC{}
	n := int(b.ueMax(avcMaxViews-1, "num_views_minus1")) + 1
	if b.err != nil {
		return nil, fmt.Errorf("H.264 subset sequence parameter set: %w", b.err)
	}
	m.ViewIDs = make([]int, n)
	for i := range m.ViewIDs {
		m.ViewIDs[i] = int(b.ueMax(avcMaxViews-1, "view_id"))
	}
	refs := func() [][2][]int {
		out := make([][2][]int, n)
		for i := 1; i < n && b.err == nil; i++ {
			for x := range 2 {
				k := int(b.ueMax(15, "num_anchor_refs or num_non_anchor_refs"))
				for range k {
					out[i][x] = append(out[i][x], int(b.ueMax(avcMaxViews-1, "anchor_ref or non_anchor_ref")))
				}
			}
		}
		return out
	}
	m.AnchorRefs = refs()
	m.NonAnchorRefs = refs()
	if b.err != nil {
		return nil, fmt.Errorf("H.264 subset sequence parameter set: %w", b.err)
	}
	s.MVC = m
	return s, nil
}

// AVCMVCHeader is nal_unit_header_mvc_extension() (H.7.3.1.1), the three
// bytes after the first of a prefix NAL unit (14) or a coded slice
// extension (20) whose svc_extension_flag is 0.
type AVCMVCHeader struct {
	NonIDR     bool
	PriorityID int
	ViewID     int
	TemporalID int
	Anchor     bool
	InterView  bool
}

// ParseAVCMVCHeader reads the MVC extension of the header of NAL unit u,
// escaped as it comes, and reports false when u has none: too short, or
// of SVC (svc_extension_flag 1).
func ParseAVCMVCHeader(u []byte) (AVCMVCHeader, bool) {
	if len(u) < 4 || u[1]&0x80 != 0 {
		return AVCMVCHeader{}, false
	}
	return AVCMVCHeader{
		NonIDR:     u[1]&0x40 != 0,
		PriorityID: int(u[1] & 0x3F),
		ViewID:     int(u[2])<<2 | int(u[3]>>6),
		TemporalID: int(u[3] >> 3 & 7),
		Anchor:     u[3]&4 != 0,
		InterView:  u[3]&2 != 0,
	}, true
}

// ScanAVCView scans the pictures of view viewID of an MVC stream, other
// than its base view, as Scan scans those of the base view: from the
// coded slice extensions (nal_unit_type 20) of the view, read with the
// subset sequence parameter sets in place of the sequence parameter sets
// (H.7.4.1.2.1), each slice taken for an IDR picture when its non_idr_flag
// is 0.
func ScanAVCView(src io.ReaderAt, size int64, viewID int) (*Stream, error) {
	return scan(src, size, func(s *Stream, w *warnings) assembler {
		a := newAssembler(s, w)
		if v, ok := a.(*avcAssembler); ok {
			v.view, v.viewID = true, viewID
		}
		return a
	})
}
