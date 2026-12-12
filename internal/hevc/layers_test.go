package hevc

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/amrshadid/go-dicom/internal/video"
)

var writeLayers = flag.Bool("write-layers", false, "write testdata/video/hevc-layers.265 from hevc-inter.265")

// twoLayers makes a stream of two layers of a stream of one: each picture
// of layer 0 is followed by the same slices as layer 1, and the video
// parameter set says layer 1 is a layer of the same pictures that is
// predicted from no other (DependencyId 1, poc_lsb_not_present_flag 1, so
// that its IDR slices read as those of layer 0 do). Layer 1 is a copy of
// layer 0, which tells what it decodes to.
func twoLayers(tb testing.TB, stream []byte) []byte {
	tb.Helper()
	var sps *video.HEVCSPS
	var out, copies []byte
	flush := func() {
		out = append(out, copies...)
		copies = copies[:0]
	}
	_, err := video.EachUnit(bytes.NewReader(stream), int64(len(stream)), func(u []byte) error {
		typ := int(u[0] >> 1 & 0x3F)
		if typ > video.HEVCNALVCLMax || u[2]&0x80 != 0 {
			flush() // a unit after the slices of a picture
		}
		switch {
		case typ == video.HEVCNALVPS:
			return nil // written with the SPS
		case typ == video.HEVCNALSPS:
			s, err := video.ParseHEVCSPS(video.Unescape(u[2:]))
			if err != nil {
				return err
			}
			if sps == nil {
				out = append(out, 0, 0, 0, 1)
				out = append(out, twoLayerVPS(tb, s)...)
			}
			sps = s
		case typ <= video.HEVCNALVCLMax:
			c := append([]byte{0, 0, 0, 1}, u...)
			c[5] = c[5]&7 | 1<<3
			copies = append(copies, c...)
		}
		out = append(out, 0, 0, 0, 1)
		out = append(out, u...)
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	flush()
	return out
}

// twoLayerVPS is the video parameter set of twoLayers for pictures of
// sps, with vps_extension() (F.7.3.2.1.1).
func twoLayerVPS(tb testing.TB, sps *video.HEVCSPS) []byte {
	tb.Helper()
	if sps.MaxSubLayers != 1 || sps.VPSID != 0 {
		tb.Fatalf("an SPS of %d sub-layers and VPS %d", sps.MaxSubLayers, sps.VPSID)
	}
	w := &bitWriter{header: []byte{video.HEVCNALVPS << 1, 1}}
	w.bits(0, 4)       // vps_video_parameter_set_id
	w.flag(true)       // vps_base_layer_internal_flag
	w.flag(true)       // vps_base_layer_available_flag
	w.bits(1, 6)       // vps_max_layers_minus1
	w.bits(0, 3)       // vps_max_sub_layers_minus1
	w.flag(true)       // vps_temporal_id_nesting_flag
	w.bits(0xFFFF, 16) // vps_reserved_0xffff_16bits
	w.bits(0, 2)       // general_profile_space
	w.flag(false)      // general_tier_flag
	w.bits(1, 5)       // general_profile_idc: Main
	w.bits(0x60000000, 32)
	w.bits(0b1001, 4) // progressive, interlaced, non-packed, frame only
	w.bits(0, 43)
	w.flag(false)
	w.bits(93, 8) // general_level_idc: 3.1
	w.flag(true)  // vps_sub_layer_ordering_info_present_flag
	w.ue(sps.MaxDecPicBuffering[0] - 1)
	w.ue(sps.MaxNumReorder[0])
	w.ue(0)
	w.bits(1, 6)  // vps_max_layer_id
	w.ue(1)       // vps_num_layer_sets_minus1
	w.flag(true)  // layer_id_included_flag[1][0]
	w.flag(true)  // layer_id_included_flag[1][1]
	w.flag(false) // vps_timing_info_present_flag
	w.flag(true)  // vps_extension_flag
	for len(w.b)%8 != 0 {
		w.flag(true) // vps_extension_alignment_bit_equal_to_one
	}
	w.bits(93, 8)                  // profile_tier_level(0, 0): general_level_idc
	w.flag(false)                  // splitting_flag
	w.bits(0b0010000000000000, 16) // scalability_mask_flag: DependencyId
	w.bits(0, 3)                   // dimension_id_len_minus1
	w.flag(false)                  // vps_nuh_layer_id_present_flag
	w.bits(1, 1)                   // dimension_id[1][0]
	w.bits(0, 4)                   // view_id_len
	w.flag(false)                  // direct_dependency_flag[1][0]
	w.ue(0)                        // num_add_layer_sets
	w.flag(false)                  // vps_sub_layers_max_minus1_present_flag
	w.flag(false)                  // max_tid_ref_present_flag
	w.flag(false)                  // default_ref_layers_active_flag
	w.ue(1)                        // vps_num_profile_tier_level_minus1
	w.ue(0)                        // num_add_olss
	w.bits(0, 2)                   // default_output_layer_idc: every layer output
	w.bits(1, 1)                   // profile_tier_level_idx[1][0]
	w.bits(1, 1)                   // profile_tier_level_idx[1][1]
	w.ue(0)                        // vps_num_rep_formats_minus1
	w.bits(sps.PicWidth, 16)
	w.bits(sps.PicHeight, 16)
	w.flag(true) // chroma_and_bit_depth_vps_present_flag
	w.bits(sps.ChromaFormatIDC, 2)
	w.bits(sps.BitDepthLuma-8, 4)
	w.bits(sps.BitDepthChroma-8, 4)
	conf := sps.ConfWinLeft|sps.ConfRight|sps.ConfTop|sps.ConfBottom != 0
	w.flag(conf) // conformance_window_vps_flag
	if conf {
		w.ue(sps.ConfWinLeft)
		w.ue(sps.ConfRight)
		w.ue(sps.ConfTop)
		w.ue(sps.ConfBottom)
	}
	w.flag(false)                       // max_one_active_ref_layer_flag
	w.flag(false)                       // vps_poc_lsb_aligned_flag
	w.flag(true)                        // poc_lsb_not_present_flag[1]
	w.flag(false)                       // sub_layer_flag_info_present_flag[1]
	w.ue(sps.MaxDecPicBuffering[0] - 1) // max_vps_dec_pic_buffering_minus1[1][0][0]
	w.ue(sps.MaxDecPicBuffering[0] - 1) // max_vps_dec_pic_buffering_minus1[1][1][0]
	w.ue(sps.MaxNumReorder[0])          // max_vps_num_reorder_pics
	w.ue(0)                             // max_vps_latency_increase_plus1
	w.ue(0)                             // direct_dep_type_len_minus2
	w.flag(false)                       // direct_dependency_all_layers_flag
	w.ue(0)                             // vps_non_vui_extension_length
	w.flag(false)                       // vps_vui_present_flag
	w.flag(false)                       // vps_extension2_flag
	return w.nal()
}

// layersStream is testdata/video/hevc-layers.265, which twoLayers makes
// of hevc-inter.265.
func layersStream(tb testing.TB) []byte {
	tb.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "hevc-inter.265"))
	if err != nil {
		tb.Fatal(err)
	}
	made := twoLayers(tb, src)
	path := filepath.Join("..", "..", "testdata", "video", "hevc-layers.265")
	if *writeLayers {
		if err := os.WriteFile(path, made, 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		tb.Fatal(err)
	}
	if !bytes.Equal(b, made) {
		tb.Fatalf("%s is not what twoLayers makes of hevc-inter.265; write it with -write-layers", path)
	}
	return b
}

func TestLayers(t *testing.T) {
	b := layersStream(t)
	ls, err := Layers(context.Background(), bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	want := []Layer{
		{ID: 0, Kind: KindBase, ViewID: -1, DependencyID: 0, Width: 64, Height: 48, ChromaFormat: 1, BitDepth: 8,
			BitDepthChroma: 8},
		{ID: 1, Kind: KindQuality, ViewID: -1, DependencyID: 1, Width: 64, Height: 48, ChromaFormat: 1, BitDepth: 8,
			BitDepthChroma: 8},
	}
	if fmt.Sprint(ls) != fmt.Sprint(want) {
		t.Fatalf("Layers gives %+v, not %+v", ls, want)
	}

	// A stream of one layer has the base layer alone.
	one, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "hevc-inter.265"))
	if err != nil {
		t.Fatal(err)
	}
	ls, err = Layers(context.Background(), bytes.NewReader(one), int64(len(one)))
	if err != nil || len(ls) != 1 || ls[0].ID != 0 || ls[0].Kind != KindBase || ls[0].Width != 64 {
		t.Fatalf("Layers of a stream of one layer: %+v, %v", ls, err)
	}
}

// TestDecodeLayers checks that each layer of hevc-layers.265 decodes to
// the frames of hevc-inter.265, the pictures of an access unit together
// with the Index of the base layer's frame, and that what Decode gives is
// the base layer.
func TestDecodeLayers(t *testing.T) {
	b := layersStream(t)
	var frames [][]byte
	err := Decode(context.Background(), bytes.NewReader(b), int64(len(b)), func(f *Frame) error {
		if f.Inter != nil {
			return f.Inter
		}
		frames = append(frames, rawFrame(f))
		return nil
	})
	if err != nil || len(frames) != 8 {
		t.Fatalf("Decode: %d frames, %v", len(frames), err)
	}
	for _, layers := range [][]int{{0, 1}, {1}, {1, 0, 1}} {
		var got []string
		err := DecodeLayers(context.Background(), bytes.NewReader(b), int64(len(b)), layers, func(f *LayerFrame) error {
			if f.Inter != nil {
				return f.Inter
			}
			if !bytes.Equal(rawFrame(&f.Frame), frames[f.Index]) {
				return fmt.Errorf("the picture of layer %d with frame %d is not that frame", f.Layer, f.Index)
			}
			got = append(got, fmt.Sprintf("%d/%d", f.Index, f.Layer))
			return nil
		})
		if err != nil {
			t.Fatalf("layers %v: %v", layers, err)
		}
		var want []string
		for i := range frames {
			if slices.Contains(layers, 0) {
				want = append(want, fmt.Sprintf("%d/0", i))
			}
			want = append(want, fmt.Sprintf("%d/1", i))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("layers %v: the pictures come as %v, not %v", layers, got, want)
		}
	}
	if err := DecodeLayers(context.Background(), bytes.NewReader(b), int64(len(b)), []int{2},
		func(*LayerFrame) error { return nil }); err == nil {
		t.Fatal("a layer the stream does not have is decoded")
	}
	stop := errors.New("stop")
	if err := DecodeLayers(context.Background(), bytes.NewReader(b), int64(len(b)), []int{0, 1},
		func(*LayerFrame) error { return stop }); err != stop {
		t.Fatalf("an error of fn comes back as %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := DecodeLayers(ctx, bytes.NewReader(b), int64(len(b)), []int{1},
		func(*LayerFrame) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled context gives %v", err)
	}
}
