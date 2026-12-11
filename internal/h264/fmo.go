package h264

import "github.com/amrshadid/go-dicom/internal/video"

// sliceGroups is the macroblock to slice group map of a picture whose
// picture parameter set has more than one slice group (H.264 8.2.2): the
// group of each macroblock, by address.
type sliceGroups struct {
	pps   *video.AVCPPS
	cycle int
	group []uint8
}

// newSliceGroups works out the map of a picture of p (8.2.2.1 to 8.2.2.8)
// for slice header h, slice_group_change_cycle included.
func newSliceGroups(p *picture, h *video.AVCSlice) *sliceGroups {
	sps, pps := h.SPS, h.PPS
	w, hMap := sps.PicWidthInMbs, sps.PicHeightInMapUnits
	size := w * hMap
	num := pps.NumSliceGroups
	units := make([]uint8, size)
	inGroup0 := min(h.SliceGroupChangeCycle*pps.SliceGroupChangeRate, size)
	dir := 0
	if pps.SliceGroupChangeDirection {
		dir = 1
	}
	switch pps.SliceGroupMapType {
	case 0: // interleaved (8.2.2.1)
		for i, g := 0, 0; i < size; g = (g + 1) % num {
			run := 1
			if g < len(pps.RunLengthMinus1) {
				run = pps.RunLengthMinus1[g] + 1
			}
			for j := 0; j < run && i+j < size; j++ {
				units[i+j] = uint8(g)
			}
			i += run
		}
	case 1: // dispersed (8.2.2.2)
		for i := range units {
			units[i] = uint8((i%w + i/w*num/2) % num)
		}
	case 2: // foreground with left-over (8.2.2.3)
		for i := range units {
			units[i] = uint8(num - 1)
		}
		for g := num - 2; g >= 0; g-- {
			if g >= len(pps.TopLeft) {
				continue
			}
			tl, br := pps.TopLeft[g], pps.BottomRight[g]
			for y := tl / w; y <= br/w && y < hMap; y++ {
				for x := tl % w; x <= br%w && x < w; x++ {
					units[y*w+x] = uint8(g)
				}
			}
		}
	case 3: // box-out (8.2.2.4)
		boxOut(units, w, hMap, inGroup0, dir)
	case 4: // raster scan (8.2.2.5)
		upperLeft := inGroup0
		if dir == 1 {
			upperLeft = size - inGroup0
		}
		for i := range units {
			if i < upperLeft {
				units[i] = uint8(dir)
			} else {
				units[i] = uint8(1 - dir)
			}
		}
	case 5: // wipe (8.2.2.6)
		upperLeft := inGroup0
		if dir == 1 {
			upperLeft = size - inGroup0
		}
		k := 0
		for x := 0; x < w; x++ {
			for y := 0; y < hMap; y++ {
				if k < upperLeft {
					units[y*w+x] = uint8(dir)
				} else {
					units[y*w+x] = uint8(1 - dir)
				}
				k++
			}
		}
	case 6: // explicit (8.2.2.7)
		for i := range units {
			if i < len(pps.SliceGroupID) {
				units[i] = uint8(pps.SliceGroupID[i])
			}
		}
	}
	// The map of macroblocks (8.2.2.8).
	group := make([]uint8, len(p.mbs))
	for i := range group {
		switch {
		case sps.FrameMbsOnly || h.FieldPic:
			group[i] = units[min(i, size-1)]
		case h.MbaffFrame:
			group[i] = units[min(i/2, size-1)]
		default:
			group[i] = units[min(i/(2*w)*w+i%w, size-1)]
		}
	}
	return &sliceGroups{pps: pps, cycle: h.SliceGroupChangeCycle, group: group}
}

// boxOut fills units with the box-out map of 8.2.2.4: the first inGroup0
// map units, spiralling out from the middle, are slice group 0.
func boxOut(units []uint8, w, h, inGroup0, dir int) {
	for i := range units {
		units[i] = 1
	}
	x, y := (w-dir)/2, (h-dir)/2
	left, top, right, bottom := x, y, x, y
	xDir, yDir := dir-1, dir
	// Every step moves along the edge of a box that grows each lap, at
	// most w+h laps of at most 2(w+h) steps, so the loop is bounded.
	for k, steps := 0, 0; k < inGroup0 && steps < 2*(w+h)*(w+h+2); steps++ {
		vacant := units[y*w+x] == 1
		if vacant {
			units[y*w+x] = 0
			k++
		}
		switch {
		case xDir == -1 && x == left:
			left = max(left-1, 0)
			x, xDir, yDir = left, 0, 2*dir-1
		case xDir == 1 && x == right:
			right = min(right+1, w-1)
			x, xDir, yDir = right, 0, 1-2*dir
		case yDir == -1 && y == top:
			top = max(top-1, 0)
			y, xDir, yDir = top, 1-2*dir, 0
		case yDir == 1 && y == bottom:
			bottom = min(bottom+1, h-1)
			y, xDir, yDir = bottom, 2*dir-1, 0
		default:
			x, y = x+xDir, y+yDir
		}
	}
}

// next is NextMbAddress (8.2.2): the macroblock after n in n's slice group.
func (g *sliceGroups) next(n int) int {
	i := n + 1
	for i < len(g.group) && g.group[i] != g.group[n] {
		i++
	}
	return i
}
