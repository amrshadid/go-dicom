package video

import "fmt"

// HEVCColorMapping is the color_mapping_table() of a picture parameter
// set (F.7.3.2.3.5): the 3D look-up table of SHVC's color gamut
// scalability, which maps the samples of a reference layer into the color
// space and bit depths of the layer predicted from it (H.8.1.4.3).
type HEVCColorMapping struct {
	// RefLayers are cm_ref_layer_id: the layers whose pictures are mapped.
	RefLayers []int
	// OctantDepth and YPartNumLog2 are cm_octant_depth and
	// cm_y_part_num_log2.
	OctantDepth, YPartNumLog2 int
	// The input and output bit depths of luma and chroma.
	InputDepthY, InputDepthC, OutputDepthY, OutputDepthC int
	// ThresholdU and ThresholdV split the chroma ranges in two when
	// OctantDepth is 1 (cm_adapt_threshold_u_delta and _v_delta).
	ThresholdU, ThresholdV int
	// Cuboids are the coefficients of each octant, by y, u and v index
	// (YSize by CSize by CSize, y first): for each of its four vertices,
	// the Y, U and V coefficients.
	Cuboids      [][4][3]int32
	YSize, CSize int
}

// parseColorMapping reads color_mapping_table() and derives its
// coefficients as the predictions and residuals of F.7.4.3.3.5 give them.
func parseColorMapping(b *bits) (*HEVCColorMapping, error) {
	m := &HEVCColorMapping{}
	n := int(b.ueMax(61, "num_cm_ref_layers_minus1")) + 1
	for range n {
		m.RefLayers = append(m.RefLayers, int(b.u(6)))
	}
	m.OctantDepth = int(b.u(2))
	m.YPartNumLog2 = int(b.u(2))
	m.InputDepthY = 8 + int(b.ueMax(8, "cm_input_luma_bit_depth_minus8"))
	m.InputDepthC = 8 + int(b.ueMax(8, "cm_input_chroma_bit_depth_minus8"))
	m.OutputDepthY = 8 + int(b.ueMax(8, "cm_output_luma_bit_depth_minus8"))
	m.OutputDepthC = 8 + int(b.ueMax(8, "cm_output_chroma_bit_depth_minus8"))
	resQuant := int(b.u(2))
	deltaBits := int(b.u(2)) + 1 // cm_flc_bits_minus1
	m.ThresholdU = 1 << (m.InputDepthC - 1)
	m.ThresholdV = m.ThresholdU
	if m.OctantDepth == 1 {
		m.ThresholdU += int(b.se())
		m.ThresholdV += int(b.se())
	}
	if b.err != nil {
		return nil, b.err
	}
	if m.OctantDepth > 1 || m.MappingShift() < 1 {
		return nil, fmt.Errorf("color_mapping_table: octant depth %d, %d luma partitions, bit depths %d to %d",
			m.OctantDepth, 1<<m.YPartNumLog2, m.InputDepthY, m.OutputDepthY)
	}
	m.YSize = 1 << (m.OctantDepth + m.YPartNumLog2)
	m.CSize = 1 << m.OctantDepth
	m.Cuboids = make([][4][3]int32, m.YSize*m.CSize*m.CSize)
	shift := m.MappingShift()
	flcBits := max(shift-resQuant-deltaBits, 0)
	// set gives vertex i of cuboid (y, u, v) its prediction, the one of
	// the cuboid below it in y or the identity, and the residual r.
	set := func(y, u, v, i int, r [3]int32) {
		var pred [3]int32
		if y == 0 {
			if i < 3 {
				pred[i] = 1024
			}
		} else {
			pred = m.Cuboids[m.index(y-1, u, v)][i]
		}
		c := &m.Cuboids[m.index(y, u, v)][i]
		for k := range 3 {
			c[k] = pred[k] + r[k]<<resQuant
		}
	}
	readRes := func() int32 {
		q := b.ueMax(1<<16, "res_coeff_q")
		sym := int32(q)<<flcBits | int32(b.u(flcBits))
		if sym != 0 && b.flag() { // res_coeff_s
			return -sym
		}
		return sym
	}
	var octant func(depth, y, u, v, length int)
	octant = func(depth, y, u, v, length int) {
		if b.err != nil {
			return
		}
		if depth < m.OctantDepth && b.flag() { // split_octant_flag
			half := length >> 1
			for l := range 2 {
				for mm := range 2 {
					for nn := range 2 {
						octant(depth+1, y+l*half<<m.YPartNumLog2, u+mm*half, v+nn*half, half)
					}
				}
			}
			return
		}
		s := m.OctantDepth - depth
		for l := range 1 << m.YPartNumLog2 {
			for i := range 4 {
				var r [3]int32
				if b.flag() { // coded_res_flag
					r = [3]int32{readRes(), readRes(), readRes()}
				}
				set(y+l<<s, u, v, i, r)
				for k := 1; k < 1<<s; k++ {
					set(y+l<<s+k, u, v, i, [3]int32{})
				}
			}
		}
		for du := range length {
			for dv := range length {
				if du == 0 && dv == 0 {
					continue
				}
				for dy := range length << m.YPartNumLog2 {
					for i := range 4 {
						set(y+dy, u+du, v+dv, i, [3]int32{})
					}
				}
			}
		}
	}
	octant(0, 0, 0, 0, 1<<m.OctantDepth)
	if b.err != nil {
		return nil, b.err
	}
	return m, nil
}

// index is the place of cuboid (y, u, v) in Cuboids.
func (m *HEVCColorMapping) index(y, u, v int) int { return (y*m.CSize+u)*m.CSize + v }

// MappingShift is the shift of the products of the coefficients:
// 10 + InputDepthY - OutputDepthY.
func (m *HEVCColorMapping) MappingShift() int { return 10 + m.InputDepthY - m.OutputDepthY }

// Cuboid is the coefficients of the octant of the sample (y, u, v), at
// the input bit depths.
func (m *HEVCColorMapping) Cuboid(y, u, v int) *[4][3]int32 {
	yi := y >> (m.InputDepthY - m.OctantDepth - m.YPartNumLog2)
	var ui, vi int
	if m.OctantDepth == 1 {
		ui, vi = btoi(u >= m.ThresholdU), btoi(v >= m.ThresholdV)
	} else {
		ui, vi = u>>(m.InputDepthC-m.OctantDepth), v>>(m.InputDepthC-m.OctantDepth)
	}
	return &m.Cuboids[m.index(min(yi, m.YSize-1), min(ui, m.CSize-1), min(vi, m.CSize-1))]
}
