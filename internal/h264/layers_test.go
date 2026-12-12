package h264

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/internal/video"
)

// TestLayersMVC: testdata/mvc.264 lists its two views, the base view first
// (see testdata/MANIFEST).
func TestLayersMVC(t *testing.T) {
	data := readTestdata(t, "mvc.264")
	got, err := Layers(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	want := []Layer{
		{ID: 0, ViewID: 0, Width: 64, Height: 48, ChromaFormat: 1, BitDepth: 8, BitDepthChroma: 8},
		{ID: 1, ViewID: 1, Width: 64, Height: 48, ChromaFormat: 1, BitDepth: 8, BitDepthChroma: 8},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// A stream of one view lists it alone, with no view_id.
	one := readTestdata(t, "inter-cavlc.264")
	got, err = Layers(context.Background(), bytes.NewReader(one), int64(len(one)))
	if err != nil || len(got) != 1 || got[0].ID != 0 || got[0].ViewID != -1 {
		t.Fatalf("%+v, %v", got, err)
	}
}

// TestDecodeLayersMVC: the base view decodes as Decode decodes it, frame
// for frame what ffmpeg gives; each picture of the other view follows the
// base frame of its access unit, with the same Index and POC, and is what
// JM gives (testdata/MANIFEST). View 1 is predicted from no other view, so
// it is also the flipped stream decoded alone.
func TestDecodeLayersMVC(t *testing.T) {
	data := readTestdata(t, "mvc.264")
	want := ffmpegMD5s(t, filepath.Join("testdata", "mvc.264"))
	var got []*LayerFrame
	var sums, views []string
	err := DecodeLayers(context.Background(), bytes.NewReader(data), int64(len(data)), []int{1, 0},
		func(f *LayerFrame) error {
			c := *f
			if f.Layer == 0 {
				sums = append(sums, frameMD5(&f.Frame))
			} else {
				views = append(views, frameMD5(&f.Frame))
			}
			c.Y, c.Cb, c.Cr = nil, nil, nil
			got = append(got, &c)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if n := compareMD5s(t, sums, want); n != 10 || len(sums) != 10 {
		t.Fatalf("%d of %d base frames match ffmpeg's", n, len(sums))
	}
	if n := compareMD5s(t, views, jmMD5s(t, "mvc.264:1")); n != 10 || len(views) != 10 {
		t.Fatalf("%d of %d frames of view 1 match JM's", n, len(views))
	}
	if len(got) != 20 {
		t.Fatalf("%d pictures, want 20", len(got))
	}
	for i := 0; i < 20; i += 2 {
		b, v := got[i], got[i+1]
		switch {
		case b.Layer != 0 || b.Inter != nil || b.Index != i/2:
			t.Fatalf("picture %d: %+v", i, b)
		case v.Layer != 1 || v.Inter != nil || v.Index != i/2 || v.POC != b.POC:
			t.Fatalf("picture %d: %+v, of base POC %d", i+1, v, b.POC)
		}
	}
	// The other view alone; an ID the stream does not have is an error.
	var alone []string
	n := 0
	err = DecodeLayers(context.Background(), bytes.NewReader(data), int64(len(data)), []int{1},
		func(f *LayerFrame) error {
			if f.Layer != 1 || f.Index != n {
				t.Errorf("%+v", f)
			}
			alone = append(alone, frameMD5(&f.Frame))
			n++
			return nil
		})
	if err != nil || n != 10 {
		t.Fatalf("%d pictures, %v", n, err)
	}
	if !reflect.DeepEqual(alone, views) {
		t.Error("view 1 alone differs from view 1 with the base view")
	}
	if err := DecodeLayers(context.Background(), bytes.NewReader(data), int64(len(data)), []int{2},
		func(*LayerFrame) error { return nil }); err == nil {
		t.Fatal("view 2 decoded")
	}
}

// TestDecodeLayersMemoryBound: views that together need more than one
// view may hold are refused before any picture.
func TestDecodeLayersMemoryBound(t *testing.T) {
	data := readTestdata(t, "mvc.264")
	err := decodeLayers(context.Background(), bytes.NewReader(data), int64(len(data)), []int{0, 1},
		options{maxSamples: 64 * 48}, func(*LayerFrame) error {
			t.Fatal("a picture came out")
			return nil
		})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("%v", err)
	}
}

// TestViewsWithin: views that together hold far more than the budget are
// over it, however their sum would wrap a 32-bit int: 1024 views of the
// largest frame, 4:4:4 and 16 frames of DPB each, sum to 2^31 modulo
// 2^32, which an int32 sum reads as negative.
func TestViewsWithin(t *testing.T) {
	big := &video.AVCSPS{PicWidthInMbs: 512, FrameHeightInMbs: 272, CodedWidth: 8192, CodedHeight: 4352,
		ChromaFormatIDC: 3, SubWidthC: 1, SubHeightC: 1, MaxDecFrameBuffering: 16}
	views := make([]*video.AVCSPS, 1024)
	for i := range views {
		views[i] = big
	}
	if per := int64(dpbFrames(big)+3) * 3 * 8192 * 4352; int32(per*1024) >= 0 {
		t.Fatalf("the test's sum %d does not wrap an int32", per*1024)
	}
	budget := maxDpbSamples(MaxSamples)
	if viewsWithin(views, budget) {
		t.Fatal("1024 views of 8192x4352 4:4:4 are within the budget")
	}
	if viewsWithin(views[:1], budget) {
		t.Fatal("one view of 8192x4352 4:4:4 with 16 frames is within the budget")
	}
	small := &video.AVCSPS{PicWidthInMbs: 4, FrameHeightInMbs: 3, CodedWidth: 64, CodedHeight: 48,
		ChromaFormatIDC: 1, SubWidthC: 2, SubHeightC: 2, LevelIDC: 30}
	if !viewsWithin([]*video.AVCSPS{small, small}, budget) {
		t.Fatal("two views of 64x48 are over the budget")
	}
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("testdata", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
