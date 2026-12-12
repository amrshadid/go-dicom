package hevc

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/video"
)

// fuzzMaxSamples keeps the frames a fuzzed parameter set declares small,
// so that the fuzzer spends its time in the slices and not in clearing
// buffers.
const fuzzMaxSamples = 256 * 256

// FuzzDecode: no stream makes the decoder panic, run past a frame buffer or
// give a frame whose planes are not the size it says, whether Decode or
// DecodeLayers decodes it. Besides the test streams, the seeds hold them
// with the range extensions turned on in their parameter sets, so that the
// fuzzer starts inside those coding tools, and hevc-layers.265, a stream
// of two layers.
func FuzzDecode(f *testing.F) {
	for _, name := range []string{"hevc.265", "hevc.ts", "hevc.mp4", "hevc-inter.265", "hevc-sao-amp.265",
		"hevc-444.265", "hevc-layers.265"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
		f.Add(b[:len(b)/2])
		if filepath.Ext(name) == ".265" && name != "hevc-layers.265" {
			for _, v := range rangeExtensionVariants {
				f.Add(withRangeExtensions(f, b, v))
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		opts := options{maxSamples: fuzzMaxSamples}
		_ = decode(context.Background(), bytes.NewReader(b), int64(len(b)), opts, func(fr *Frame) error {
			checkFrame(t, fr)
			return nil
		})
		_ = decodeLayers(context.Background(), bytes.NewReader(b), int64(len(b)), []int{0, 1, 2}, opts,
			func(fr *LayerFrame) error {
				checkFrame(t, &fr.Frame)
				return nil
			})
	})
}

// checkFrame fails t when the planes of fr are not the size it says, or
// hold a luma sample above its bit depth.
func checkFrame(t *testing.T, fr *Frame) {
	t.Helper()
	if fr.Inter != nil {
		return
	}
	if fr.Width <= 0 || fr.Height <= 0 || len(fr.Y) < (fr.Height-1)*fr.YStride+fr.Width {
		t.Fatalf("frame %d: a luma plane of %d for %dx%d", fr.Index, len(fr.Y), fr.Width, fr.Height)
	}
	cw, ch := fr.Width, fr.Height
	switch fr.ChromaFormat {
	case 1:
		cw, ch = (fr.Width+1)/2, (fr.Height+1)/2
	case 2:
		cw = (fr.Width + 1) / 2
	}
	if fr.ChromaFormat != 0 && (len(fr.Cb) < (ch-1)*fr.CStride+cw || len(fr.Cr) < (ch-1)*fr.CStride+cw) {
		t.Fatalf("frame %d: chroma planes of %d and %d for %dx%d", fr.Index, len(fr.Cb), len(fr.Cr), cw, ch)
	}
	top := uint16(1)<<fr.BitDepth - 1
	for _, v := range fr.Y[:fr.Width] {
		if v > top {
			t.Fatalf("frame %d: a luma sample of %d at %d bits", fr.Index, v, fr.BitDepth)
		}
	}
}

// TestRangeExtensionSeeds: the parameter sets FuzzDecode's seeds rewrite
// parse, with the range and multilayer extensions as written.
func TestRangeExtensionSeeds(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "hevc-444.265"))
	if err != nil {
		t.Fatal(err)
	}
	v := rangeExtensionVariants[1]
	seed := withRangeExtensions(t, b, v)
	var nSPS, nPPS int
	_, err = video.EachUnit(bytes.NewReader(seed), int64(len(seed)), func(u []byte) error {
		switch int(u[0] >> 1 & 0x3F) {
		case video.HEVCNALSPS:
			sps, err := video.ParseHEVCSPS(video.Unescape(u[2:]))
			if err != nil {
				t.Fatal(err)
			}
			got := [9]bool{sps.TransformSkipRotation, sps.TransformSkipContext, sps.ImplicitRDPCM, sps.ExplicitRDPCM,
				sps.ExtendedPrecision, sps.IntraSmoothingDisabled, sps.HighPrecisionOffsets,
				sps.PersistentRiceAdaptation, sps.CabacBypassAlignment}
			if got != v.sps || sps.MultilayerExtension != v.multilayer {
				t.Errorf("sps_range_extension() %v, want %v; multilayer %v", got, v.sps, sps.MultilayerExtension)
			}
			nSPS++
		case video.HEVCNALPPS:
			pps, err := video.ParseHEVCPPS(video.Unescape(u[2:]))
			if err != nil {
				t.Fatal(err)
			}
			if pps.Log2MaxTransformSkipSize != 3 || !pps.CrossComponentPrediction ||
				len(pps.CbQPOffsetList) != 2 || pps.CrQPOffsetList[1] != -1 || pps.Log2SAOOffsetScaleChroma != 1 ||
				pps.MultilayerExtension != v.multilayer {
				t.Errorf("pps_range_extension() %+v", pps)
			}
			nPPS++
		}
		return nil
	})
	if err != nil || nSPS == 0 || nPPS == 0 {
		t.Fatalf("%d SPS, %d PPS: %v", nSPS, nPPS, err)
	}
}

// TestSCCSeeds: the parameter sets of FuzzDecode's screen content seeds
// parse, with the screen content extensions as written.
func TestSCCSeeds(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "hevc-444.265"))
	if err != nil {
		t.Fatal(err)
	}
	seed := withRangeExtensions(t, b, rangeExtensions{scc: true, currPicRef: true})
	var nSPS, nPPS int
	_, err = video.EachUnit(bytes.NewReader(seed), int64(len(seed)), func(u []byte) error {
		switch int(u[0] >> 1 & 0x3F) {
		case video.HEVCNALSPS:
			sps, err := video.ParseHEVCSPS(video.Unescape(u[2:]))
			if err != nil {
				t.Fatal(err)
			}
			e := sps.SCC
			if e == nil || !e.CurrPicRef || !e.PaletteMode || e.PaletteMaxSize != 8 || e.PaletteMaxPredictorSize != 12 ||
				len(e.PredictorInit) != 3 || len(e.PredictorInit[2]) != 2 || e.PredictorInit[1][1] != 278 ||
				e.MotionVectorResolution != 1 || !e.IntraBoundaryFilteringDisabled {
				t.Errorf("sps_scc_extension() %+v", e)
			}
			nSPS++
		case video.HEVCNALPPS:
			pps, err := video.ParseHEVCPPS(video.Unescape(u[2:]))
			if err != nil {
				t.Fatal(err)
			}
			e := pps.SCC
			if e == nil || !e.CurrPicRef || !e.ACT || e.ACTQPOffset != [3]int{-5, -4, -3} || !e.PredictorInitPresent ||
				len(e.PredictorInit) != 3 || e.PredictorInit[2][1] != 375 {
				t.Errorf("pps_scc_extension() %+v", e)
			}
			nPPS++
		}
		return nil
	})
	if err != nil || nSPS == 0 || nPPS == 0 {
		t.Fatalf("%d SPS, %d PPS: %v", nSPS, nPPS, err)
	}
}

// rangeExtensions is what withRangeExtensions writes: the nine flags of
// sps_range_extension() in their order, and of pps_range_extension()
// whether cross-component prediction and chroma QP offset lists are on;
// multilayer adds sps_multilayer_extension() and pps_multilayer_extension()
// as the base layer of an MV-HEVC or SHVC stream may carry them, which
// change nothing of how the base layer decodes; scc adds
// sps_scc_extension() and pps_scc_extension() with palette mode, whole
// sample motion vectors, no intra boundary filters, predictor
// initializers in both, and the adaptive color transform in a 4:4:4
// stream, and currPicRef the current picture as a reference. The slices
// were not coded for them, so they decode to errors or other pictures; the
// seeds are there to start the fuzzer inside those tools.
type rangeExtensions struct {
	sps                 [9]bool
	ccp, chromaQPOffset bool
	multilayer          bool
	scc, currPicRef     bool
}

var rangeExtensionVariants = []rangeExtensions{
	// The tools of the transform and the residual, without the two that
	// change how coefficients are binarized.
	{sps: [9]bool{true, true, true, true, false, true, true, true, false}, ccp: true},
	// Everything.
	{sps: [9]bool{true, true, true, true, true, true, true, true, true}, ccp: true, chromaQPOffset: true,
		multilayer: true},
	// The screen content coding tools, without and with intra block copy.
	{scc: true},
	{scc: true, currPicRef: true},
}

// withRangeExtensions rewrites the SPS and PPS NAL units of the Annex B
// stream b, whose extension flags are 0, to carry sps_range_extension()
// and pps_range_extension() as v says; the other units are kept as they
// are.
func withRangeExtensions(tb testing.TB, b []byte, v rangeExtensions) []byte {
	tb.Helper()
	var out []byte
	chroma444 := false
	bdY, bdC := 8, 8
	_, err := video.EachUnit(bytes.NewReader(b), int64(len(b)), func(u []byte) error {
		u = append([]byte(nil), u...)
		typ := int(u[0] >> 1 & 0x3F)
		switch typ {
		case video.HEVCNALSPS:
			sps, err := video.ParseHEVCSPS(video.Unescape(u[2:]))
			if err == nil {
				chroma444 = sps.ChromaFormatIDC == 3
				bdY, bdC = sps.BitDepthLuma, sps.BitDepthChroma
			}
			w := extensionWriter(tb, u)
			w.bits(3, 2) // sps_extension_present_flag, sps_range_extension_flag
			w.flag(v.multilayer)
			w.flag(false) // sps_3d_extension_flag
			w.flag(v.scc)
			w.bits(0, 4) // sps_extension_4bits
			for _, f := range v.sps {
				w.flag(f)
			}
			if v.multilayer {
				w.flag(true) // inter_view_mv_vert_constraint_flag
			}
			if v.scc {
				w.flag(v.currPicRef) // sps_curr_pic_ref_enabled_flag
				w.flag(true)         // palette_mode_enabled_flag
				w.ue(8)              // palette_max_size
				w.ue(4)              // delta_palette_max_predictor_size
				w.flag(true)         // sps_palette_predictor_initializers_present_flag
				w.ue(1)              // sps_num_palette_predictor_initializers_minus1
				w.paletteEntries(bdY, bdC)
				w.bits(1, 2) // motion_vector_resolution_control_idc
				w.flag(true) // intra_boundary_filtering_disabled_flag
			}
			u = w.nal()
		case video.HEVCNALPPS:
			pps, err := video.ParseHEVCPPS(video.Unescape(u[2:]))
			if err != nil {
				break
			}
			w := extensionWriter(tb, u)
			w.bits(3, 2) // pps_extension_present_flag, pps_range_extension_flag
			w.flag(v.multilayer)
			w.flag(false) // pps_3d_extension_flag
			w.flag(v.scc)
			w.bits(0, 4) // pps_extension_4bits
			if pps.TransformSkip {
				w.ue(1) // log2_max_transform_skip_block_size_minus2
			}
			w.flag(v.ccp && chroma444)
			w.flag(v.chromaQPOffset)
			if v.chromaQPOffset {
				w.ue(0) // diff_cu_chroma_qp_offset_depth
				w.ue(1) // chroma_qp_offset_list_len_minus1
				for range 2 {
					w.se(2) // cb_qp_offset_list
					w.se(-1)
				}
			}
			w.ue(1) // log2_sao_offset_scale_luma
			w.ue(1) // log2_sao_offset_scale_chroma
			if v.multilayer {
				w.flag(true)  // poc_reset_info_present_flag
				w.flag(false) // pps_infer_scaling_list_flag
				w.ue(0)       // num_ref_loc_offsets
				w.flag(false) // color_mapping_enabled_flag
			}
			if v.scc {
				w.flag(v.currPicRef) // pps_curr_pic_ref_enabled_flag
				w.flag(chroma444)    // residual_adaptive_color_transform_enabled_flag
				if chroma444 {
					w.flag(false) // pps_slice_act_qp_offsets_present_flag
					w.se(0)       // pps_act_y_qp_offset_plus5
					w.se(1)       // pps_act_cb_qp_offset_plus5
					w.se(0)       // pps_act_cr_qp_offset_plus3
				}
				w.flag(true)  // pps_palette_predictor_initializers_present_flag
				w.ue(2)       // pps_num_palette_predictor_initializers
				w.flag(false) // monochrome_palette_flag
				w.ue(bdY - 8) // luma_bit_depth_entry_minus8
				w.ue(bdC - 8) // chroma_bit_depth_entry_minus8
				w.paletteEntries(bdY, bdC)
			}
			u = w.nal()
		}
		out = append(out, 0, 0, 0, 1)
		out = append(out, u...)
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return out
}

// bitWriter writes the RBSP of a NAL unit bit by bit.
type bitWriter struct {
	header []byte
	b      []bool
}

// extensionWriter starts the RBSP of the parameter set NAL unit u again
// at its extension present flag: the bit before rbsp_stop_one_bit.
func extensionWriter(tb testing.TB, u []byte) *bitWriter {
	tb.Helper()
	rbsp := video.Unescape(u[2:])
	var b []bool
	for _, c := range rbsp {
		for i := 7; i >= 0; i-- {
			b = append(b, c>>i&1 == 1)
		}
	}
	stop := len(b) - 1
	for stop >= 0 && !b[stop] {
		stop--
	}
	if stop < 1 || b[stop-1] {
		tb.Fatalf("a parameter set whose extension flag is already set")
	}
	return &bitWriter{header: u[:2], b: b[:stop-1]}
}

func (w *bitWriter) flag(f bool) { w.b = append(w.b, f) }

// bits writes n bits of value v, high bit first.
func (w *bitWriter) bits(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.flag(v>>i&1 == 1)
	}
}

func (w *bitWriter) ue(v int) {
	n := 0
	for (v+1)>>n > 1 {
		n++
	}
	w.bits(0, n)
	w.bits(v+1, n+1)
}

// paletteEntries writes two palette predictor initializers for each of
// three components, at bit depths bdY and bdC.
func (w *bitWriter) paletteEntries(bdY, bdC int) {
	for c, bd := range []int{bdY, bdC, bdC} {
		for i := range 2 {
			w.bits((c*97+i*181)%(1<<bd), bd)
		}
	}
}

func (w *bitWriter) se(v int) {
	if v > 0 {
		w.ue(2*v - 1)
	} else {
		w.ue(-2 * v)
	}
}

// nal ends the RBSP with rbsp_trailing_bits() and returns the NAL unit,
// with emulation prevention bytes.
func (w *bitWriter) nal() []byte {
	w.flag(true)
	for len(w.b)%8 != 0 {
		w.flag(false)
	}
	out := append([]byte(nil), w.header...)
	zeros := 0
	for i := 0; i < len(w.b); i += 8 {
		var c byte
		for _, f := range w.b[i : i+8] {
			c <<= 1
			if f {
				c |= 1
			}
		}
		if zeros >= 2 && c <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		out = append(out, c)
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}
