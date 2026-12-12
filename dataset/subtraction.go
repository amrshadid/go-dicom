package dataset

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/internal/draw"
)

// MaskSubtraction is one item of a Mask Subtraction Sequence (0028,6100):
// how the frames of an X-ray angiography or fluoroscopy image are shown
// with a mask subtracted, as the image's Mask module (PS3.3 C.7.6.10) or a
// presentation state's (C.11.13) gives it. Frame numbers count from 1, as
// the standard counts them.
type MaskSubtraction struct {
	// Operation is Mask Operation (0028,6101): AVG_SUB subtracts the
	// average of MaskFrames; TID subtracts frame n - TIDOffset from frame
	// n; REV_TID subtracts frame (f - TIDOffset) - (n - f) from frame n,
	// f being the first frame of FrameRange.
	Operation string
	// FrameRange is Applicable Frame Range (0028,6102): pairs of a first
	// and a last frame, inclusive, the frames the item subtracts from. Nil
	// is every frame the operation can subtract from: for AVG_SUB every
	// frame up to the last less ContrastAveraging plus 1, and for TID
	// every frame whose mask is a frame of the image.
	FrameRange []int
	// MaskFrames is Mask Frame Numbers (0028,6110), the frames AVG_SUB
	// averages into its mask.
	MaskFrames []int
	// ContrastAveraging is Contrast Frame Averaging (0028,6112): how many
	// frames, starting with the frame drawn, are averaged before the mask
	// is subtracted. 0 and 1 average none.
	ContrastAveraging int
	// Shift is Mask Sub-pixel Shift (0028,6114), in pixels: a positive
	// row shift moves the mask toward the lower rows and a positive column
	// shift toward the left hand column, the mask then sampled between
	// pixels linearly.
	Shift [2]float64
	// TIDOffset is TID Offset (0028,6120). The standard takes an empty one
	// as 1; here 0 is 0.
	TIDOffset int
	// Regions shift parts of the mask by their own shifts in place of
	// Shift, as a presentation state's Region Pixel Shift Sequence
	// (0028,9502) does: a pixel inside several takes the last one's.
	Regions []MaskShiftRegion
	// IntensityLUTs are a presentation state's Pixel Intensity
	// Relationship LUTs (PS3.3 C.11.19): a frame one names is put through
	// its table in place of the image's Modality LUT before the mask is
	// subtracted, as PS3.4 N.2.5.1 says; a frame none names takes the
	// Modality LUT. The first that names a frame is the one used.
	IntensityLUTs []MaskIntensityLUT
}

// MaskIntensityLUT is a table that takes the stored values of frames into
// logarithmic space, where a mask is subtracted (PS3.3 C.11.19, LUT
// Function TO_LOG).
type MaskIntensityLUT struct {
	// FrameRange is LUT Frame Range (0028,9507): pairs of a first and a
	// last frame, counted from 1, inclusive.
	FrameRange []int
	// FirstMapped is the stored value the first entry is for (the second
	// value of LUT Descriptor). A value before it takes the first entry
	// and one past the last entry the last, as for any LUT of C.11.
	FirstMapped int
	// Data are the entries.
	Data []uint16
}

// intensity is the table of m that names frame n, counted from 1, as a
// function of the stored value; nil when none does.
func (m *MaskSubtraction) intensity(n int) func(float64) float64 {
	for i := range m.IntensityLUTs {
		l := &m.IntensityLUTs[i]
		if len(l.Data) == 0 {
			continue
		}
		for j := 0; j+1 < len(l.FrameRange); j += 2 {
			if n >= l.FrameRange[j] && n <= l.FrameRange[j+1] {
				t := &lut{first: l.FirstMapped, entries: l.Data}
				return t.at
			}
		}
	}
	return nil
}

// MaskShiftRegion is a part of a mask shifted on its own (PS3.3 C.11.19).
type MaskShiftRegion struct {
	// Shift is its Mask Sub-pixel Shift (0028,6114), as MaskSubtraction's.
	Shift [2]float64
	// Vertices is Vertices of the Region (0028,9503), (row, column) pixel
	// numbers counted from 1, a closed polygon; a pixel whose center is
	// inside it, or on its edge, is in the region. Nil is every pixel.
	Vertices [][2]float64
}

// framesFor says which frames, counted from 1, make the contrast and the
// mask of frame n of an image of count frames, and false when the item
// does not subtract from frame n.
func (m *MaskSubtraction) framesFor(n, count int) (contrast, mask []int, ok bool, err error) {
	op := strings.TrimSpace(m.Operation)
	switch op {
	case "AVG_SUB", "TID", "REV_TID":
	default:
		return nil, nil, false, fmt.Errorf("render: Mask Operation %q; it is AVG_SUB, TID or REV_TID (PS3.3 C.7.6.10.1)", m.Operation)
	}
	if len(m.FrameRange)%2 != 0 {
		return nil, nil, false, fmt.Errorf("render: an Applicable Frame Range of %d numbers; it is pairs", len(m.FrameRange))
	}
	if op == "REV_TID" && len(m.FrameRange) == 0 {
		return nil, nil, false, fmt.Errorf("render: REV_TID with no Applicable Frame Range; C.7.6.10.1 requires one")
	}
	average := max(m.ContrastAveraging, 1)
	if len(m.FrameRange) > 0 {
		in := false
		for i := 0; i < len(m.FrameRange); i += 2 {
			if n >= m.FrameRange[i] && n <= m.FrameRange[i+1] {
				in = true
			}
		}
		if !in {
			return nil, nil, false, nil
		}
	} else if op == "AVG_SUB" && n > count-average+1 {
		return nil, nil, false, nil
	}
	for k := n; k < n+average && k <= count; k++ {
		contrast = append(contrast, k)
	}
	switch op {
	case "AVG_SUB":
		if len(m.MaskFrames) == 0 {
			return nil, nil, false, fmt.Errorf("render: AVG_SUB with no Mask Frame Numbers")
		}
		for _, k := range m.MaskFrames {
			if k < 1 || k > count {
				return nil, nil, false, fmt.Errorf("render: mask frame %d of an image of %d frames", k, count)
			}
		}
		mask = m.MaskFrames
	case "TID":
		mask = []int{n - m.TIDOffset}
	case "REV_TID":
		first := m.FrameRange[0]
		mask = []int{(first - m.TIDOffset) - (n - first)}
	}
	if mask[0] < 1 || mask[0] > count {
		// A TID mask before the first frame or after the last: the frame
		// is shown as it is.
		return nil, nil, false, nil
	}
	return contrast, mask, true, nil
}

// subtracted is frame f, counted from 0, after its Modality LUT with the
// mask RenderOptions.Subtraction gives it subtracted, a value a pixel; nil
// when no item subtracts from it. The first item that names the frame is
// the one applied.
func (r *renderer) subtracted(f int) ([]float64, error) {
	if len(r.opts.Subtraction) == 0 || r.info.SamplesPerPixel != 1 {
		return nil, nil
	}
	count := r.info.NumberOfFrames
	for i := range r.opts.Subtraction {
		m := &r.opts.Subtraction[i]
		contrast, mask, ok, err := m.framesFor(f+1, count)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out, err := r.averaged(m, contrast)
		if err != nil {
			return nil, err
		}
		under, err := r.averaged(m, mask)
		if err != nil {
			return nil, err
		}
		under = m.shift(under, r.info.Columns, r.info.Rows)
		for j := range out {
			out[j] -= under[j]
		}
		return out, nil
	}
	return nil, nil
}

// averaged is the average of the frames listed, counted from 1, after
// their Pixel Intensity Relationship LUT where m has one for them and
// their Modality LUT otherwise, a value a pixel.
func (r *renderer) averaged(m *MaskSubtraction, frames []int) ([]float64, error) {
	columns := r.info.Columns
	perFrame := r.info.Rows * columns
	out := make([]float64, perFrame)
	for _, n := range frames {
		f := n - 1
		modality := m.intensity(n)
		if modality == nil {
			modality = r.modality(f)
		}
		for y := 0; y < r.info.Rows; y += r.bandRows {
			if err := r.ctx.Err(); err != nil {
				return nil, err
			}
			end := min(y+r.bandRows, r.info.Rows)
			if err := r.load(f, y, end); err != nil {
				return nil, err
			}
			for i := y * columns; i < end*columns; i++ {
				out[i] += modality(r.sample(f*perFrame + i))
			}
		}
	}
	if len(frames) > 1 {
		for i := range out {
			out[i] /= float64(len(frames))
		}
	}
	return out, nil
}

// shift moves the mask v by Shift, and the pixels of each region by its
// own.
func (m *MaskSubtraction) shift(v []float64, columns, rows int) []float64 {
	out := v
	if m.Shift != [2]float64{} {
		out = shifted(v, columns, rows, m.Shift)
	}
	if len(m.Regions) == 0 {
		return out
	}
	// The region of each pixel, the last that holds it; -1 for none.
	which := make([]int, len(v))
	for i := range which {
		which[i] = -1
	}
	for k := range m.Regions {
		region := &m.Regions[k]
		pts := make([][2]float64, len(region.Vertices))
		for i, q := range region.Vertices {
			pts[i] = [2]float64{q[1], q[0]}
		}
		for y := 0; y < rows; y++ {
			for x := 0; x < columns; x++ {
				if len(pts) == 0 || draw.Closed(float64(x+1), float64(y+1), pts) {
					which[y*columns+x] = k
				}
			}
		}
	}
	result := slices.Clone(out)
	for k, region := range m.Regions {
		moved := v
		if region.Shift != [2]float64{} {
			moved = shifted(v, columns, rows, region.Shift)
		}
		for i, w := range which {
			if w == k {
				result[i] = moved[i]
			}
		}
	}
	return result
}

// shifted is the mask v moved by shift, rows then columns (C.7.6.10.1.2):
// the value at row y, column x is the mask's at row y - shift[0], column
// x + shift[1], between pixels linearly and at the edge the edge's.
func shifted(v []float64, columns, rows int, shift [2]float64) []float64 {
	out := make([]float64, len(v))
	at := func(x, y int) float64 {
		return v[min(max(y, 0), rows-1)*columns+min(max(x, 0), columns-1)]
	}
	for y := 0; y < rows; y++ {
		sy := float64(y) - shift[0]
		y0 := int(math.Floor(sy))
		fy := sy - float64(y0)
		for x := 0; x < columns; x++ {
			sx := float64(x) + shift[1]
			x0 := int(math.Floor(sx))
			fx := sx - float64(x0)
			top := at(x0, y0)*(1-fx) + at(x0+1, y0)*fx
			bottom := at(x0, y0+1)*(1-fx) + at(x0+1, y0+1)*fx
			out[y*columns+x] = top*(1-fy) + bottom*fy
		}
	}
	return out
}
