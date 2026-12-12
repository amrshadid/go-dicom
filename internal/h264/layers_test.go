package h264

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
// for frame what ffmpeg gives; each picture of the other view follows
// the base frame of its access unit with Err set, as not decoded, and no
// samples.
func TestDecodeLayersMVC(t *testing.T) {
	data := readTestdata(t, "mvc.264")
	want := ffmpegMD5s(t, filepath.Join("testdata", "mvc.264"))
	var got []*LayerFrame
	var sums []string
	err := DecodeLayers(context.Background(), bytes.NewReader(data), int64(len(data)), []int{1, 0},
		func(f *LayerFrame) error {
			c := *f
			if f.Layer == 0 {
				sums = append(sums, frameMD5(&f.Frame))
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
	if len(got) != 20 {
		t.Fatalf("%d pictures, want 20", len(got))
	}
	for i := 0; i < 20; i += 2 {
		b, v := got[i], got[i+1]
		switch {
		case b.Layer != 0 || b.Err != nil || b.Index != i/2:
			t.Fatalf("picture %d: %+v", i, b)
		case v.Layer != 1 || !errors.Is(v.Err, ErrUnsupported) || v.Index != i/2 || v.POC != b.POC:
			t.Fatalf("picture %d: %+v, of base POC %d", i+1, v, b.POC)
		}
	}
	// The other view alone; an ID the stream does not have is an error.
	n := 0
	err = DecodeLayers(context.Background(), bytes.NewReader(data), int64(len(data)), []int{1},
		func(f *LayerFrame) error {
			if f.Layer != 1 || f.Index != n || f.Err == nil {
				t.Errorf("%+v", f)
			}
			n++
			return nil
		})
	if err != nil || n != 10 {
		t.Fatalf("%d pictures, %v", n, err)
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

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("testdata", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
