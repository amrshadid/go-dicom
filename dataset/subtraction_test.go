package dataset_test

import (
	"image"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// TestRenderSubtractsMasks: the levels below are worked by hand from PS3.3
// C.7.6.10.1. Frame k (from 1) holds 10k + j at column j, and Range
// -100 to 155 draws a difference d at level d + 100.
func TestRenderSubtractsMasks(t *testing.T) {
	const frames, columns = 5, 4
	var px []int
	for k := 1; k <= frames; k++ {
		for j := 0; j < columns; j++ {
			px = append(px, 10*k+j)
		}
	}
	ds := picture{allocated: 16, stored: 16, photometric: "MONOCHROME2", frames: frames, px: words(px...)}.dataset()
	same := func(v int) []uint8 { return []uint8{uint8(v), uint8(v), uint8(v), uint8(v)} }
	native := func(k int) []uint8 {
		return []uint8{uint8(100 + 10*k), uint8(101 + 10*k), uint8(102 + 10*k), uint8(103 + 10*k)}
	}
	cases := []struct {
		name  string
		items []dataset.MaskSubtraction
		frame int // from 1
		want  []uint8
	}{
		{"AVG_SUB of frames 1 and 2", []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1, 2}}}, 4, same(125)},
		{"TID 2", []dataset.MaskSubtraction{{Operation: "TID", TIDOffset: 2}}, 5, same(120)},
		{"TID with no mask frame", []dataset.MaskSubtraction{{Operation: "TID", TIDOffset: 2}}, 1, native(1)},
		{"REV_TID", []dataset.MaskSubtraction{{Operation: "REV_TID", TIDOffset: 1, FrameRange: []int{3, 5}}}, 4, same(130)},
		{"outside the range", []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1}, FrameRange: []int{3, 4}}}, 5, native(5)},
		{"contrast averaged", []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1}, ContrastAveraging: 2}}, 2, same(115)},
		{"too near the end to average", []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1}, ContrastAveraging: 2}}, 5, native(5)},
		{"shifted a column left", []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1}, Shift: [2]float64{0, 1}}}, 3, []uint8{119, 119, 119, 120}},
		{"shifted half a column right", []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1}, Shift: [2]float64{0, -0.5}}}, 3, []uint8{120, 121, 121, 121}},
		{"the first item that names the frame", []dataset.MaskSubtraction{
			{Operation: "TID", TIDOffset: 1, FrameRange: []int{1, 2}},
			{Operation: "TID", TIDOffset: 3},
		}, 4, same(130)},
	}
	for _, c := range cases {
		opts := &dataset.RenderOptions{Range: &[2]float64{-100, 155}, Subtraction: c.items}
		img, err := ds.RenderFrame(c.frame-1, opts)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := img.(*image.Gray).Pix; !sameLevels(got, c.want) {
			t.Errorf("%s: frame %d is %v, want %v", c.name, c.frame, got, c.want)
		}
		// Read a frame at a time, the masks are read the same.
		err = ds.RenderFramesFrom(memoryFrames{ds}, []int{c.frame - 1}, opts, func(_ int, img image.Image) error {
			var got []uint8
			for x := 0; x < columns; x++ {
				r, _, _, _ := img.At(x, 0).RGBA()
				got = append(got, uint8(r>>8))
			}
			if !sameLevels(got, c.want) {
				t.Errorf("%s: read from frames, frame %d is %v, want %v", c.name, c.frame, got, c.want)
			}
			return nil
		})
		if err != nil {
			t.Errorf("%s: RenderFramesFrom: %v", c.name, err)
		}
	}

	// With no window and no range, a subtracted frame spans its own
	// differences: here all 25, so all one level.
	img, err := ds.RenderFrame(3, &dataset.RenderOptions{Subtraction: []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1, 2}}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := img.(*image.Gray).Pix; got[0] != got[3] {
		t.Errorf("a flat difference is drawn as %v", got)
	}

	for _, bad := range []dataset.MaskSubtraction{
		{Operation: "MAX_SUB"},
		{Operation: "AVG_SUB"},
		{Operation: "AVG_SUB", MaskFrames: []int{6}},
		{Operation: "REV_TID", TIDOffset: 1},
		{Operation: "TID", FrameRange: []int{1}},
	} {
		_, err := ds.RenderFrame(3, &dataset.RenderOptions{Subtraction: []dataset.MaskSubtraction{bad}})
		if err == nil || !strings.Contains(err.Error(), "render:") {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
