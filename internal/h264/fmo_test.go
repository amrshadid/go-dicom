package h264

import (
	"testing"

	"github.com/amrshadid/go-dicom/internal/video"
)

// FuzzSliceGroups builds slice group maps of every type from arbitrary
// parameters: the map must cover every macroblock, and NextMbAddress must
// walk each group once, in increasing order.
func FuzzSliceGroups(f *testing.F) {
	for t := range byte(7) {
		f.Add([]byte{t, 11, 9, 3, 5, 2, 1, 0, 7, 1, 2, 3, 4, 5, 6, 7, 8})
		f.Add([]byte{t, 1, 1, 1, 0, 0, 0, 1, 0})
		f.Add([]byte{t, 44, 36, 7, 200, 9, 1, 2, 255, 0, 3})
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		at := func(i int) int {
			if i < len(data) {
				return int(data[i])
			}
			return 0
		}
		w, hMap := 1+at(1)%45, 1+at(2)%37
		num := 2 + at(3)%7
		size := w * hMap
		pps := &video.AVCPPS{NumSliceGroups: num, SliceGroupMapType: at(0) % 7,
			SliceGroupChangeDirection: at(6)&1 != 0, SliceGroupChangeRate: 1 + at(5)%size}
		rest := data[min(len(data), 9):]
		for i := range num {
			pps.RunLengthMinus1 = append(pps.RunLengthMinus1, at(9+i)*at(10+i))
			pps.TopLeft = append(pps.TopLeft, at(9+i)*7%(size+3))
			pps.BottomRight = append(pps.BottomRight, at(10+i)*11%(size+3))
		}
		for i := range size {
			if len(rest) > 0 {
				pps.SliceGroupID = append(pps.SliceGroupID, int(rest[i%len(rest)])%num)
			}
		}
		units := (size + pps.SliceGroupChangeRate - 1) / pps.SliceGroupChangeRate
		sps := &video.AVCSPS{PicWidthInMbs: w, PicHeightInMapUnits: hMap, FrameMbsOnly: at(7)%3 == 0,
			MbAdaptiveFrameField: at(7)%3 == 1}
		h := &video.AVCSlice{SPS: sps, PPS: pps, SliceGroupChangeCycle: at(4) % (units + 2),
			FieldPic: !sps.FrameMbsOnly && at(8)&1 != 0}
		h.MbaffFrame = sps.MbAdaptiveFrameField && !h.FieldPic
		mbs := size
		if !sps.FrameMbsOnly && !h.FieldPic {
			mbs = 2 * size
		}
		g := newSliceGroups(&picture{mbs: make([]mbInfo, mbs)}, h)
		if len(g.group) != mbs {
			t.Fatalf("a map of %d macroblocks, want %d", len(g.group), mbs)
		}
		seen := make([]bool, mbs)
		for first := range mbs {
			if seen[first] {
				continue
			}
			for n := first; n < mbs; n = g.next(n) {
				if seen[n] || g.group[n] != g.group[first] {
					t.Fatalf("macroblock %d walked twice or across groups", n)
				}
				seen[n] = true
			}
		}
	})
}

// TestBoxOut checks the box-out map of 8.2.2.4 on a 5x3 picture: group 0
// spirals out from the middle, clockwise for direction 0 and
// counterclockwise for 1, worked by hand from the clause.
func TestBoxOut(t *testing.T) {
	for _, c := range []struct {
		dir, n int
		want   string
	}{
		{0, 4, "10011" + "10011" + "11111"},
		{1, 4, "11111" + "11001" + "11001"},
		{0, 15, "00000" + "00000" + "00000"},
		{1, 0, "11111" + "11111" + "11111"},
	} {
		units := make([]uint8, 15)
		boxOut(units, 5, 3, c.n, c.dir)
		got := ""
		for _, u := range units {
			got += string('0' + rune(u))
		}
		if got != c.want {
			t.Errorf("direction %d, %d in group 0: %s, want %s", c.dir, c.n, got, c.want)
		}
	}
}
