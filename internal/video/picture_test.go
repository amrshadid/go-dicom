package video

import "testing"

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
