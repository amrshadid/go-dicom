package h264

import (
	"fmt"

	"github.com/amrshadid/go-dicom/internal/video"
)

// Slice data partitioning (Extended profile): a slice's data split over
// three NAL units by the category of each syntax element (7.3.2.8,
// 7.3.2.9, the categories of 7.3.4 and 7.3.5). Partition A has the slice
// header and the category 2 elements: the macroblock types, the
// prediction modes and motion vectors, coded_block_pattern and
// mb_qp_delta. Partition B has category 3, the residual of the intra
// macroblocks with their PCM samples, and partition C category 4, the
// residual of the inter macroblocks. The macroblocks are parsed from A,
// each reading its residual from B or C in turn.

// nal_unit_type 2, 3 and 4 (Table 7-1).
const (
	avcNALPartitionA = 2
	avcNALPartitionB = 3
	avcNALPartitionC = 4
)

// partition is a slice of partitioned data: partition A, and B and C when
// they came.
type partition struct {
	h    *video.AVCSlice
	rbsp []byte
	pos  int // the bit of A's slice data, after slice_id
	id   int // slice_id
	// b and c are the RBSPs of partitions B and C, nil when absent, and
	// bPos and cPos the bits their slice data begin at.
	b, c       []byte
	bPos, cPos int
}

// beginPartition keeps partition A of slice h until its partitions B and
// C have come.
func (d *decoder) beginPartition(h *video.AVCSlice, rbsp []byte) error {
	if h.PPS.EntropyCodingMode {
		// Partitions are coded with CAVLC only: CABAC's arithmetic
		// codeword cannot be split (7.4.2.2).
		return fmt.Errorf("h264: frame %d: slice data partitioning with CABAC", d.cur.index)
	}
	var r reader
	r.Reset(rbsp, h.DataBit)
	id := int(r.UE()) // slice_id
	if r.Over() {
		return fmt.Errorf("h264: frame %d: %w", d.cur.index, errOver)
	}
	d.part = &partition{h: h, rbsp: rbsp, pos: r.Pos(), id: id}
	return nil
}

// add takes partition B or C (nal_unit_type t) of the kept slice when its
// slice_id, color plane id and redundant_pic_cnt say it is one of its
// partitions (7.3.2.9); another is not of a slice that is decoded.
func (p *partition) add(t int, rbsp []byte) {
	var r reader
	r.Reset(rbsp, 0)
	if int(r.UE()) != p.id {
		return
	}
	if p.h.SPS.SeparateColorPlane && int(r.U(2)) != p.h.ColorPlane {
		return
	}
	if p.h.PPS.RedundantPicCntPresent && r.UE() != 0 {
		return
	}
	if r.Over() {
		return
	}
	if t == avcNALPartitionB {
		p.b, p.bPos = rbsp, r.Pos()
	} else {
		p.c, p.cPos = rbsp, r.Pos()
	}
}

// flushPartition decodes the kept slice with the partitions that came.
func (d *decoder) flushPartition() error {
	p := d.part
	d.part = nil
	if d.cur == nil {
		return nil
	}
	return d.slice.decode(d, d.planes[p.h.ColorPlane], p.h, p.rbsp, p)
}

// res is the reader of the current macroblock's residual: partition B for
// an intra macroblock and C for an inter one, when the slice is
// partitioned.
func (s *sliceDecoder) res() *reader {
	switch {
	case !s.parts:
		return &s.r
	case s.intra:
		return &s.rB
	}
	return &s.rC
}

// partsOver says which partition a macroblock read past the end of: one
// that is absent reads as empty, so a macroblock that needs it is not
// decoded.
func (s *sliceDecoder) partsOver() error {
	switch {
	case !s.parts:
		return nil
	case s.rB.Over():
		return fmt.Errorf("slice data partition B is missing or ends early: %w", errOver)
	case s.rC.Over():
		return fmt.Errorf("slice data partition C is missing or ends early: %w", errOver)
	}
	return nil
}
