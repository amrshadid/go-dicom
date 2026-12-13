package dataset_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/testvideo"
	"github.com/amrshadid/go-dicom/tag"
)

// layersInstance is a video instance holding hevc-layers.265: eight frames
// of two layers, the second a copy of the first.
func layersInstance(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds := testvideo.Instance(t, "1.2.3.7", testvideo.HEVCMP51, testvideo.Stream(t, "hevc-layers.265"), 2)
	setIS(t, ds, tag.New(0x0028, 0x0008), "8")
	return ds
}

func TestVideoLayersOfADataSet(t *testing.T) {
	ds := layersInstance(t)
	ls, err := ds.VideoLayers(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].Kind != compress.LayerBase || ls[1].ID != 1 || ls[1].Kind != compress.LayerQuality {
		t.Fatalf("%+v", ls)
	}
	var frames [][]byte
	if err := ds.DecodeVideo(nil, 0, func(_ int, samples []byte) error {
		frames = append(frames, bytes.Clone(samples))
		return nil
	}); err != nil || len(frames) != 8 {
		t.Fatalf("DecodeVideo: %d frames, %v", len(frames), err)
	}
	n := 0
	err = ds.DecodeVideoLayers(nil, 0, []int{1, 0}, func(p compress.VideoLayerPicture) error {
		if p.Index != n/2 || p.Layer != n%2 || !bytes.Equal(p.Samples, frames[p.Index]) {
			t.Fatalf("picture %d: frame %d of layer %d", n, p.Index, p.Layer)
		}
		n++
		return nil
	})
	if err != nil || n != 16 {
		t.Fatalf("DecodeVideoLayers: %d pictures, %v", n, err)
	}
	if err := ds.DecodeVideoLayers(nil, 0, []int{2}, func(compress.VideoLayerPicture) error {
		return nil
	}); err == nil {
		t.Fatal("a layer the video does not have is decoded")
	}
	stop := errors.New("stop")
	if err := ds.DecodeVideoLayers(nil, 0, []int{1}, func(compress.VideoLayerPicture) error {
		return stop
	}); err != stop {
		t.Fatalf("an error of use came back as %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ds.DecodeVideoLayersContext(ctx, nil, 0, []int{1}, func(compress.VideoLayerPicture) error {
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a done context: %v", err)
	}

	// The base layer's pictures are checked against Rows and Columns.
	setUS(t, ds, tag.New(0x0028, 0x0010), 50)
	if err := ds.DecodeVideoLayers(nil, 0, []int{0}, func(compress.VideoLayerPicture) error {
		return nil
	}); err == nil {
		t.Fatal("pictures of 64x48 where the data set says 64x50 are given")
	}

	// A data set of one layer lists its base layer.
	one := testvideo.Instance(t, "1.2.3.8", testvideo.HEVCMP51, testvideo.Stream(t, "hevc.265"), 1)
	ls, err = one.VideoLayers(nil, 0)
	if err != nil || len(ls) != 1 || ls[0].Kind != compress.LayerBase || ls[0].Width != 64 {
		t.Fatalf("%+v, %v", ls, err)
	}
}
