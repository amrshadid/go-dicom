package video

import "fmt"

// The scalability types of scalability_mask_flag (H.265 Table F.1).
const (
	HEVCScalabilityDepth      = 0 // DepthLayerFlag
	HEVCScalabilityView       = 1 // ViewOrderIdx
	HEVCScalabilityDependency = 2 // DependencyId: spatial or quality
	HEVCScalabilityAux        = 3 // AuxId: an alpha plane or a depth map
)

// HEVCMaxLayers bounds the layers of a video parameter set: nuh_layer_id
// is 0 to 62 (F.7.4.2.2; 63 is reserved for extensions), so
// vps_max_layers_minus1 is at most 62.
const HEVCMaxLayers = 63

// HEVCVPS is what this module reads of a video parameter set (H.265
// 7.3.2.1 and the vps_extension() of F.7.3.2.1.1): the layers of a
// multilayer stream (MV-HEVC, SHVC) and how they are predicted from one
// another. Without vps_extension() it describes the base layer alone.
type HEVCVPS struct {
	ID int
	// BaseLayerInternal is vps_base_layer_internal_flag: the base layer is
	// in the stream. When it is not, the base layer is provided by
	// external means (F.8.1.1), as for a hybrid codec scalability stream.
	BaseLayerInternal  bool
	BaseLayerAvailable bool
	MaxSubLayers       int
	// Layers are the layers in their order in the VPS, the base layer
	// (nuh_layer_id 0) first.
	Layers []HEVCLayer
	// ScalabilityMask has bit i set when scalability_mask_flag[i] is.
	ScalabilityMask uint16
	// RepFormats are the rep_format() structures of the VPS.
	RepFormats []HEVCRepFormat
	// DefaultRefLayersActive, MaxOneActiveRefLayer and PocLsbAligned are
	// default_ref_layers_active_flag, max_one_active_ref_layer_flag and
	// vps_poc_lsb_aligned_flag.
	DefaultRefLayersActive, MaxOneActiveRefLayer, PocLsbAligned bool
}

// HEVCLayer is one layer of a video parameter set.
type HEVCLayer struct {
	// ID is layer_id_in_nuh: the nuh_layer_id of the layer's NAL units.
	ID int
	// Dimension is dimension_id of each scalability type the mask has,
	// by type (HEVCScalabilityDepth...), 0 for the others.
	Dimension [16]int
	// ViewID is view_id_val of the layer's ViewOrderIdx.
	ViewID int
	// RefLayers are the nuh_layer_id of the direct reference layers, in
	// their order in the VPS (IdDirectRefLayer, F.7.4.3.1.1).
	RefLayers []int
	// SamplePred and MotionPred tell, for each of RefLayers, whether its
	// pictures are used for inter-layer sample and motion prediction
	// (direct_dependency_type, F.7.4.3.1.1).
	SamplePred, MotionPred []bool
	// MaxTidILRefPicsPlus1 is max_tid_il_ref_pics_plus1 of each of
	// RefLayers for this layer.
	MaxTidILRefPicsPlus1 []int
	// MaxSubLayersMinus1 is sub_layers_vps_max_minus1.
	MaxSubLayersMinus1 int
	// RepFormat is vps_rep_format_idx: the index in RepFormats.
	RepFormat int
	// PocLsbNotPresent is poc_lsb_not_present_flag.
	PocLsbNotPresent bool
	// MaxDecPicBuffering is the largest max_vps_dec_pic_buffering_minus1
	// + 1 of the layer in dpb_size() (F.7.3.2.1.3), over the output layer
	// sets and sub-layers, and 0 when dpb_size() gives none.
	MaxDecPicBuffering int
}

// HEVCRepFormat is a rep_format() of the VPS (F.7.3.2.1.2): the format of
// the pictures of the layers that use it.
type HEVCRepFormat struct {
	Width, Height                            int
	ChromaFormatIDC                          int
	SeparateColorPlane                       bool
	BitDepthLuma, BitDepthChroma             int
	ConfLeft, ConfRight, ConfTop, ConfBottom int
}

// Layer is the layer whose nuh_layer_id is id, or nil.
func (v *HEVCVPS) Layer(id int) *HEVCLayer {
	for i := range v.Layers {
		if v.Layers[i].ID == id {
			return &v.Layers[i]
		}
	}
	return nil
}

// ParseHEVCVPS reads a video parameter set from its RBSP, the two-byte
// NAL unit header removed.
func ParseHEVCVPS(rbsp []byte) (*HEVCVPS, error) {
	b := newBits(rbsp)
	v := &HEVCVPS{}
	v.ID = int(b.u(4))
	v.BaseLayerInternal = b.flag()
	v.BaseLayerAvailable = b.flag()
	maxLayers := min(int(b.u(6)), HEVCMaxLayers-1) + 1
	v.MaxSubLayers = int(b.u(3)) + 1
	if v.MaxSubLayers > 7 {
		return nil, fmt.Errorf("H.265 video parameter set: vps_max_sub_layers_minus1 is %d", v.MaxSubLayers-1)
	}
	b.skip(1 + 16) // vps_temporal_id_nesting_flag, vps_reserved_0xffff_16bits
	parsePTLPresent(b, true, v.MaxSubLayers-1)
	ordering := b.flag()
	for i := 0; i < v.MaxSubLayers && b.err == nil; i++ {
		if !ordering && i > 0 {
			break
		}
		b.ueMax(15, "vps_max_dec_pic_buffering_minus1")
		b.ueMax(15, "vps_max_num_reorder_pics")
		b.ue() // vps_max_latency_increase_plus1
	}
	maxLayerID := int(b.u(6))
	numLayerSets := int(b.ueMax(1023, "vps_num_layer_sets_minus1")) + 1
	// layerSets are LayerSetLayerIdList (F.7.4.3.1).
	layerSets := make([][]int, 1, numLayerSets)
	layerSets[0] = []int{0}
	for i := 1; i < numLayerSets && b.err == nil; i++ {
		var ids []int
		for m := 0; m <= maxLayerID; m++ {
			if b.flag() { // layer_id_included_flag
				ids = append(ids, m)
			}
		}
		layerSets = append(layerSets, ids)
	}
	if b.flag() { // vps_timing_info_present_flag
		b.skip(64)
		if b.flag() { // vps_poc_proportional_to_timing_flag
			b.ue()
		}
		n := int(b.ueMax(uint32(numLayerSets), "vps_num_hrd_parameters"))
		for i := 0; i < n && b.err == nil; i++ {
			b.ueMax(uint32(numLayerSets-1), "hrd_layer_set_idx")
			common := i == 0
			if i > 0 {
				common = b.flag()
			}
			hevcHRD(b, common, v.MaxSubLayers-1)
		}
	}
	v.Layers = []HEVCLayer{{ID: 0, RefLayers: nil, MaxSubLayersMinus1: v.MaxSubLayers - 1}}
	if b.err != nil {
		return nil, fmt.Errorf("H.265 video parameter set: %w", b.err)
	}
	if !b.flag() || maxLayers == 1 { // vps_extension_flag
		return v, nil
	}
	for b.pos()%8 != 0 {
		b.skip(1) // vps_extension_alignment_bit_equal_to_one
	}
	if err := v.parseExtension(b, maxLayers, layerSets, numLayerSets); err != nil {
		return nil, fmt.Errorf("H.265 video parameter set: %w", err)
	}
	return v, nil
}

// parseExtension reads vps_extension() (F.7.3.2.1.1) up to
// direct_dependency_type, which is all that decoding uses; the VUI after
// it is not read.
func (v *HEVCVPS) parseExtension(b *bits, maxLayers int, layerSets [][]int, baseSets int) error {
	if v.BaseLayerInternal {
		parsePTLPresent(b, false, v.MaxSubLayers-1)
	}
	splitting := b.flag()
	var types []int // the scalability types the mask has, in order
	for i := 0; i < 16; i++ {
		if b.flag() {
			v.ScalabilityMask |= 1 << i
			types = append(types, i)
		}
	}
	dimLen := make([]int, len(types))
	for j := 0; j < len(types)-btoi(splitting); j++ {
		dimLen[j] = int(b.u(3)) + 1
	}
	if splitting && len(types) > 0 {
		sum := 0
		for j := 0; j < len(types)-1; j++ {
			sum += dimLen[j]
		}
		if sum >= 6 {
			return fmt.Errorf("the dimension_id lengths add up to %d bits of nuh_layer_id's 6", sum)
		}
		dimLen[len(types)-1] = 6 - sum
	}
	idPresent := b.flag() // vps_nuh_layer_id_present_flag
	v.Layers = make([]HEVCLayer, maxLayers)
	idx := map[int]int{0: 0}
	for i := 1; i < maxLayers && b.err == nil; i++ {
		l := &v.Layers[i]
		l.ID = i
		if idPresent {
			l.ID = int(b.u(6))
		}
		if l.ID <= v.Layers[i-1].ID || l.ID > HEVCMaxLayers-1 {
			return fmt.Errorf("layer_id_in_nuh[%d] is %d after %d", i, l.ID, v.Layers[i-1].ID)
		}
		idx[l.ID] = i
		offset := 0 // with splitting_flag, dimension_id are the bits of nuh_layer_id from the least significant up
		for j, t := range types {
			if splitting {
				l.Dimension[t] = l.ID >> offset & (1<<dimLen[j] - 1)
				offset += dimLen[j]
			} else {
				l.Dimension[t] = int(b.u(dimLen[j]))
			}
		}
	}
	// NumViews counts the distinct ViewOrderIdx (F.7.4.3.1.1).
	var views []int
	for _, l := range v.Layers {
		if !containsInt(views, l.Dimension[HEVCScalabilityView]) {
			views = append(views, l.Dimension[HEVCScalabilityView])
		}
	}
	viewIDLen := int(b.u(4))
	viewIDs := map[int]int{}
	if viewIDLen > 0 {
		for _, vo := range views {
			viewIDs[vo] = int(b.u(viewIDLen))
		}
	}
	for i := range v.Layers {
		v.Layers[i].ViewID = viewIDs[v.Layers[i].Dimension[HEVCScalabilityView]]
	}
	direct := make([][]bool, maxLayers)
	for i := range direct {
		direct[i] = make([]bool, maxLayers)
	}
	for i := 1; i < maxLayers && b.err == nil; i++ {
		for j := 0; j < i; j++ {
			if direct[i][j] = b.flag(); direct[i][j] {
				v.Layers[i].RefLayers = append(v.Layers[i].RefLayers, v.Layers[j].ID)
			}
		}
	}
	// The layers each layer depends on, directly or not, and the tree
	// partitions of the independent layers (F.7.4.3.1.1).
	dependsOn := make([][]bool, maxLayers)
	for i := range v.Layers {
		dependsOn[i] = make([]bool, maxLayers)
		for j := 0; j < i; j++ {
			if direct[i][j] {
				dependsOn[i][j] = true
				for k := 0; k < j; k++ {
					dependsOn[i][k] = dependsOn[i][k] || dependsOn[j][k]
				}
			}
		}
	}
	var trees [][]int // TreePartitionLayerIdList
	for i, l := range v.Layers {
		if len(l.RefLayers) != 0 {
			continue
		}
		tree := []int{l.ID}
		for j := i + 1; j < maxLayers; j++ {
			if dependsOn[j][i] {
				tree = append(tree, v.Layers[j].ID)
			}
		}
		trees = append(trees, tree)
	}
	if len(trees) > 1 {
		n := int(b.ueMax(1023, "num_add_layer_sets"))
		for i := 0; i < n && b.err == nil; i++ {
			var ids []int
			for j := 1; j < len(trees); j++ {
				bitsLen := 1
				for 1<<bitsLen < len(trees[j])+1 {
					bitsLen++
				}
				highest := int(b.u(bitsLen)) // highest_layer_idx_plus1
				if highest > len(trees[j]) {
					return fmt.Errorf("highest_layer_idx_plus1 is %d of a tree of %d layers", highest, len(trees[j]))
				}
				ids = append(ids, trees[j][:highest]...)
			}
			layerSets = append(layerSets, ids)
		}
	}
	if b.flag() { // vps_sub_layers_max_minus1_present_flag
		for i := range v.Layers {
			v.Layers[i].MaxSubLayersMinus1 = int(b.u(3))
		}
	} else {
		for i := range v.Layers {
			v.Layers[i].MaxSubLayersMinus1 = v.MaxSubLayers - 1
		}
	}
	tidPresent := b.flag() // max_tid_ref_present_flag
	maxTid := make([][]int, maxLayers)
	for i := range maxTid {
		maxTid[i] = make([]int, maxLayers)
	}
	for i := 0; i < maxLayers-1; i++ {
		for j := i + 1; j < maxLayers; j++ {
			maxTid[i][j] = 7
			if tidPresent && direct[j][i] {
				maxTid[i][j] = int(b.u(3))
			}
		}
	}
	v.DefaultRefLayersActive = b.flag()
	numPTL := int(b.ueMax(63, "vps_num_profile_tier_level_minus1")) + 1
	first := 1
	if v.BaseLayerInternal {
		first = 2
	}
	for i := first; i < numPTL && b.err == nil; i++ {
		parsePTLPresent(b, b.flag(), v.MaxSubLayers-1)
	}
	numOLS := len(layerSets)
	defaultOutput := 0
	if len(layerSets) > 1 {
		numOLS += int(b.ueMax(1023, "num_add_olss"))
		defaultOutput = int(b.u(2)) // default_output_layer_idc
	}
	ptlBits := bitLen(numPTL)
	// olsSets and necessary are OlsIdxToLsIdx and NecessaryLayerFlag.
	olsSets := make([]int, numOLS)
	necessary := make([][]bool, numOLS)
	necessary[0] = []bool{true}
	numSubLayersInSet := func(ls int) int {
		m := 0
		for _, id := range layerSets[ls] {
			if k, ok := idx[id]; ok {
				m = max(m, v.Layers[k].MaxSubLayersMinus1)
			}
		}
		return m
	}
	for i := 1; i < numOLS && b.err == nil; i++ {
		ls := i
		if len(layerSets) > 2 && i >= len(layerSets) {
			ls = int(b.u(bitLen(len(layerSets)-1))) + 1 // layer_set_idx_for_ols_minus1
		}
		if ls >= len(layerSets) {
			return fmt.Errorf("output layer set %d is of layer set %d of %d", i, ls, len(layerSets))
		}
		olsSets[i] = ls
		ids := layerSets[ls]
		output := make([]bool, len(ids))
		switch {
		case i >= baseSets || defaultOutput == 2:
			for j := range ids {
				output[j] = b.flag() // output_layer_flag
			}
		case defaultOutput == 1:
			if len(ids) > 0 {
				output[len(ids)-1] = true
			}
		default:
			for j := range output {
				output[j] = true
			}
		}
		need := make([]bool, len(ids))
		for j, id := range ids {
			if !output[j] {
				continue
			}
			need[j] = true
			c, ok := idx[id]
			for r := 0; r < j && ok; r++ {
				if rr, ok := idx[ids[r]]; ok && dependsOn[c][rr] {
					need[r] = true
				}
			}
		}
		necessary[i] = need
		for j := range ids {
			if need[j] && numPTL > 1 {
				b.u(ptlBits) // profile_tier_level_idx
			}
		}
		outputs, highest := 0, -1
		for j, id := range ids {
			if output[j] {
				outputs++
				highest = id
			}
		}
		if k, ok := idx[highest]; outputs == 1 && ok && len(v.Layers[k].RefLayers) > 0 {
			b.skip(1) // alt_output_layer_flag
		}
	}
	numRep := int(b.ueMax(255, "vps_num_rep_formats_minus1")) + 1
	for i := 0; i < numRep && b.err == nil; i++ {
		var r HEVCRepFormat
		r.Width = int(b.u(16))
		r.Height = int(b.u(16))
		if b.flag() { // chroma_and_bit_depth_vps_present_flag
			r.ChromaFormatIDC = int(b.u(2))
			if r.ChromaFormatIDC == 3 {
				r.SeparateColorPlane = b.flag()
			}
			r.BitDepthLuma = int(b.u(4)) + 8
			r.BitDepthChroma = int(b.u(4)) + 8
		} else if i > 0 {
			p := v.RepFormats[i-1]
			r.ChromaFormatIDC, r.SeparateColorPlane = p.ChromaFormatIDC, p.SeparateColorPlane
			r.BitDepthLuma, r.BitDepthChroma = p.BitDepthLuma, p.BitDepthChroma
		} else {
			return fmt.Errorf("the first rep_format() has no chroma format and bit depths")
		}
		if b.flag() { // conformance_window_vps_flag
			r.ConfLeft = int(b.ueMax(1<<16, "conf_win_vps_left_offset"))
			r.ConfRight = int(b.ueMax(1<<16, "conf_win_vps_right_offset"))
			r.ConfTop = int(b.ueMax(1<<16, "conf_win_vps_top_offset"))
			r.ConfBottom = int(b.ueMax(1<<16, "conf_win_vps_bottom_offset"))
		}
		v.RepFormats = append(v.RepFormats, r)
	}
	idxPresent := numRep > 1 && b.flag() // rep_format_idx_present_flag
	for i := range v.Layers {
		switch {
		case idxPresent && (i > 0 || !v.BaseLayerInternal):
			v.Layers[i].RepFormat = int(b.u(bitLen(numRep)))
			if v.Layers[i].RepFormat >= numRep {
				return fmt.Errorf("vps_rep_format_idx is %d of %d", v.Layers[i].RepFormat, numRep)
			}
		case !idxPresent:
			v.Layers[i].RepFormat = min(i, numRep-1)
		}
	}
	v.MaxOneActiveRefLayer = b.flag()
	v.PocLsbAligned = b.flag()
	for i := 1; i < maxLayers; i++ {
		if len(v.Layers[i].RefLayers) == 0 {
			v.Layers[i].PocLsbNotPresent = b.flag()
		}
	}
	// dpb_size() (F.7.3.2.1.3): the largest buffer each layer needs.
	for i := 1; i < numOLS && b.err == nil; i++ {
		ls := olsSets[i]
		infoPresent := b.flag() // sub_layer_flag_info_present_flag
		for j := 0; j <= numSubLayersInSet(ls) && b.err == nil; j++ {
			if j > 0 && infoPresent && !b.flag() { // sub_layer_dpb_info_present_flag
				continue
			}
			if j > 0 && !infoPresent {
				continue
			}
			for k, id := range layerSets[ls] {
				if necessary[i][k] && (v.BaseLayerInternal || id != 0) {
					n := int(b.ueMax(15, "max_vps_dec_pic_buffering_minus1")) + 1
					if c, ok := idx[id]; ok {
						v.Layers[c].MaxDecPicBuffering = max(v.Layers[c].MaxDecPicBuffering, n)
					}
				}
			}
			b.ueMax(15, "max_vps_num_reorder_pics")
			b.ue() // max_vps_latency_increase_plus1
		}
	}
	typeLen := int(b.ueMax(30, "direct_dep_type_len_minus2")) + 2
	all := b.flag() // direct_dependency_all_layers_flag
	allType := 0
	if all {
		allType = int(b.u(typeLen))
	}
	for i := range v.Layers {
		l := &v.Layers[i]
		for j := 0; j < i; j++ {
			if !direct[i][j] {
				continue
			}
			t := allType
			if !all && (v.BaseLayerInternal || j > 0) {
				t = int(b.u(typeLen))
			}
			// direct_dependency_type 0 is sample prediction, 1 motion,
			// 2 both (F.7.4.3.1.1).
			l.SamplePred = append(l.SamplePred, (t+1)&1 != 0)
			l.MotionPred = append(l.MotionPred, (t+1)&2 != 0)
			l.MaxTidILRefPicsPlus1 = append(l.MaxTidILRefPicsPlus1, maxTid[j][i])
		}
	}
	if b.err != nil {
		return b.err
	}
	return nil
}

// parsePTLPresent reads profile_tier_level(profilePresentFlag,
// maxSubLayersMinus1).
func parsePTLPresent(b *bits, profilePresent bool, maxSubLayersMinus1 int) HEVCProfileTierLevel {
	if profilePresent {
		return parsePTL(b, maxSubLayersMinus1)
	}
	var p HEVCProfileTierLevel
	p.LevelIDC = int(b.u(8))
	skipSubLayerPTL(b, maxSubLayersMinus1)
	return p
}

// bitLen is Ceil(Log2(n)), and 1 at least, the length of a u(v) index of
// n values as the VPS extension codes it.
func bitLen(n int) int {
	l := 1
	for 1<<l < n {
		l++
	}
	return l
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
