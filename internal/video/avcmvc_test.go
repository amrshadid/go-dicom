package video

import (
	"encoding/hex"
	"reflect"
	"testing"
)

// The subset sequence parameter set and the start of the first coded slice
// extension of internal/h264/testdata/mvc.264: Stereo High, views 0 and 1,
// neither predicted from the other.
var (
	mvcSubsetSPS, _ = hex.DecodeString("6f80000a4b34411ec044000003000400000300c83c48944aaf8542a440")
	mvcSliceExt, _  = hex.DecodeString("740000458841007f")
)

func TestParseAVCSubsetSPS(t *testing.T) {
	s, err := ParseAVCSubsetSPS(Unescape(mvcSubsetSPS[1:]))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != 1 || s.ProfileIDC != 128 || s.Width != 64 || s.Height != 48 || s.MVC == nil {
		t.Fatalf("%+v", s)
	}
	want := &AVCMVC{ViewIDs: []int{0, 1}, AnchorRefs: make([][2][]int, 2), NonAnchorRefs: make([][2][]int, 2)}
	if !reflect.DeepEqual(s.MVC, want) {
		t.Fatalf("%+v, want %+v", s.MVC, want)
	}
	if s.MVC.VOIdx(1) != 1 || s.MVC.VOIdx(0) != 0 || s.MVC.VOIdx(7) != -1 {
		t.Fatal("VOIdx")
	}
	// A sequence parameter set read as a subset one has no MVC extension.
	sps := nalsOf(readTestdata(t, "avc.264"))[0]
	if s, err := ParseAVCSubsetSPS(Unescape(sps[1:])); err != nil || s.MVC != nil {
		t.Fatalf("%+v, %v", s, err)
	}
	// Cut short inside the extension, it is an error.
	if _, err := ParseAVCSubsetSPS(Unescape(mvcSubsetSPS[1:20])); err == nil {
		t.Fatal("truncated subset SPS parsed")
	}
}

func TestParseAVCMVCHeader(t *testing.T) {
	h, ok := ParseAVCMVCHeader(mvcSliceExt)
	if want := (AVCMVCHeader{ViewID: 1, Anchor: true}); !ok || h != want {
		t.Fatalf("%+v, %v", h, ok)
	}
	// non_idr_flag, priority_id 5, view_id 1023, temporal_id 7,
	// inter_view_flag.
	h, ok = ParseAVCMVCHeader([]byte{0x74, 0x45, 0xFF, 0xFB})
	if want := (AVCMVCHeader{NonIDR: true, PriorityID: 5, ViewID: 1023, TemporalID: 7, InterView: true}); !ok || h != want {
		t.Fatalf("%+v, %v", h, ok)
	}
	// An SVC header (svc_extension_flag 1), or one cut short, is not MVC.
	if _, ok := ParseAVCMVCHeader([]byte{0x74, 0x80, 0, 0}); ok {
		t.Fatal("SVC header read as MVC")
	}
	if _, ok := ParseAVCMVCHeader(mvcSliceExt[:3]); ok {
		t.Fatal("short header read")
	}
}
