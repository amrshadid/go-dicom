package video

import (
	"fmt"
	"testing"
)

// TestHEVCPOCReset: a picture order count reset of a layer above 0
// (poc_reset_idc 2, F.8.3.1) restarts the count at 0 and decreases that
// of the pictures before it, which are output first.
func TestHEVCPOCReset(t *testing.T) {
	sps := &HEVCSPS{Log2MaxPOCLsb: 4, MaxSubLayers: 1, MaxDecPicBuffering: [8]int{4}}
	s := &Stream{}
	a := newHEVCAssembler(s, &warnings{})
	a.layer = 1
	for _, h := range []HEVCSlice{
		{NALType: hevcIDRNLP, POCLsb: 0},
		{NALType: 1, POCLsb: 1},
		{NALType: 1, POCLsb: 2},
		{NALType: 1, POCLsb: 3, POCResetIDC: 2},
		{NALType: 1, POCLsb: 1},
	} {
		h.Layer, h.SPS, h.FirstInPic, h.PicOutput, h.SliceType, h.POCMsbCycle = 1, sps, true, true, 1, -1
		a.slice(&h)
	}
	a.end()
	var orders, decrements []int64
	for _, p := range s.Pictures {
		orders, decrements = append(orders, p.Order), append(decrements, p.Decrement)
	}
	if fmt.Sprint(orders) != "[0 1 2 0 1]" || fmt.Sprint(decrements) != "[0 0 0 3 0]" {
		t.Fatalf("PicOrderCntVal %v, decrements %v", orders, decrements)
	}
	for i, f := range s.Frames {
		if f.Pictures[0] != i {
			t.Fatalf("frame %d is picture %d", i, f.Pictures[0])
		}
	}
}

// TestAVCOrderAfterMMCO5 checks the picture order count of type 1 after a
// picture with memory_management_control_operation 5: that picture counts
// as frame_num 0 afterwards (7.4.3), so the next frame_num 1 does not wrap
// FrameNumOffset (8.2.1.2). Counting it from the old frame_num put the
// pictures after it out of output order.
func TestAVCOrderAfterMMCO5(t *testing.T) {
	sps := &AVCSPS{Log2MaxFrameNum: 4, POCType: 1, OffsetForRefFrame: []int32{1, 4, -3}}
	s := &Stream{}
	a := newAVCAssembler(s, &warnings{})
	for _, h := range []avcSliceHeader{
		{nalType: avcIDR, nalRefIDC: 1, sliceType: 7, frameNum: 0},
		{nalType: avcSlice, nalRefIDC: 1, sliceType: 5, frameNum: 1},
		{nalType: avcSlice, nalRefIDC: 1, sliceType: 5, frameNum: 2, mmco5: true},
		{nalType: avcSlice, nalRefIDC: 1, sliceType: 5, frameNum: 1},
		{nalType: avcSlice, nalRefIDC: 1, sliceType: 5, frameNum: 2},
	} {
		h.sps = sps
		a.begin(&h)
	}
	type order struct {
		seq   int
		order int64
	}
	want := []order{{0, 0}, {0, 1}, {1, 0}, {1, 1}, {1, 5}}
	for i, p := range s.Pictures {
		if got := (order{p.Sequence, p.Order}); got != want[i] {
			t.Errorf("picture %d: sequence %d order %d, want %d %d", i, got.seq, got.order, want[i].seq, want[i].order)
		}
	}
}

// TestAVCSwitchingPictures checks that SP and SI slices mark their picture
// Switching, and that an SP frame is told as one.
func TestAVCSwitchingPictures(t *testing.T) {
	sps := &AVCSPS{Log2MaxFrameNum: 4, POCType: 2}
	s := &Stream{}
	a := newAVCAssembler(s, &warnings{})
	for i, typ := range []int{7, 9, 8, 5, 3, 2} { // I, SI, SP, P, SP and I, I
		h := &avcSliceHeader{nalType: avcSlice, nalRefIDC: 1, sliceType: typ, frameNum: i, sps: sps}
		if i == 0 {
			h.nalType = avcIDR
		}
		a.slice(h)
		if typ == 3 {
			a.slice(&avcSliceHeader{nalType: avcSlice, nalRefIDC: 1, sliceType: 2, frameNum: i, firstMb: 1, sps: sps})
		}
	}
	a.end()
	want := []struct {
		typ       byte
		switching bool
	}{{'I', false}, {'I', true}, {'P', true}, {'P', false}, {'P', true}, {'I', false}}
	if len(s.Pictures) != len(want) {
		t.Fatalf("%d pictures, want %d", len(s.Pictures), len(want))
	}
	for i, p := range s.Pictures {
		if p.Type != want[i].typ || p.Switching != want[i].switching {
			t.Errorf("picture %d: %c switching %v, want %c %v", i, p.Type, p.Switching, want[i].typ, want[i].switching)
		}
	}
	e := s.InterFrame(2)
	if e == nil || !e.Switching || e.Coding() != "an SP" {
		t.Fatalf("frame 2: %v", e)
	}
	if got := e.Error(); got != "frame 2 (counted from 0) is an SP frame, predicted from other frames, "+
		"and is not decoded; the nearest frames that decode are 1 and 5" {
		t.Errorf("%s", got)
	}
	if e := s.InterFrame(3); e == nil || e.Coding() != "a P" {
		t.Errorf("frame 3: %v", e)
	}
}
