package compress

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const testHEVCSyntax = "1.2.840.10008.1.2.4.107"

// layersStream is the test stream of two layers: hevc-inter.265, and its
// pictures again as layer 1.
func layersStream(t *testing.T, monochrome bool) VideoStream {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "video", "hevc-layers.265"))
	if err != nil {
		t.Fatal(err)
	}
	return VideoStream{TransferSyntax: testHEVCSyntax, Data: bytes.NewReader(data), Size: int64(len(data)),
		Monochrome: monochrome}
}

func TestVideoLayers(t *testing.T) {
	for _, mono := range []bool{false, true} {
		ls, err := VideoLayers(context.Background(), layersStream(t, mono))
		if err != nil {
			t.Fatal(err)
		}
		spp := 3
		if mono {
			spp = 1
		}
		if len(ls) != 2 {
			t.Fatalf("%d layers: %+v", len(ls), ls)
		}
		for i, kind := range []VideoLayerKind{LayerBase, LayerQuality} {
			l := ls[i]
			if l.ID != i || l.Kind != kind || l.ViewID != -1 || l.DependencyID != i || len(l.DependsOn) != 0 ||
				l.Width != 64 || l.Height != 48 || l.SamplesPerPixel != spp || l.BitsStored != 8 {
				t.Errorf("layer %d: %+v", i, l)
			}
		}
		if ls[1].Kind.String() != "quality" {
			t.Errorf("the kind of layer 1 is %q", ls[1].Kind)
		}
	}
}

// TestDecodeVideoLayers: the pictures of both layers come in output
// order, those of a frame together, each as DecodeVideo gives the frame.
func TestDecodeVideoLayers(t *testing.T) {
	d, _ := VideoDecoderFor(testHEVCSyntax)
	var frames [][]byte
	if err := d.DecodeVideo(context.Background(), layersStream(t, false), func(f VideoFrame) error {
		frames = append(frames, bytes.Clone(f.Samples))
		return f.Err
	}); err != nil || len(frames) != 8 {
		t.Fatalf("DecodeVideo: %d frames, %v", len(frames), err)
	}
	n := 0
	err := DecodeVideoLayers(context.Background(), layersStream(t, false), []int{0, 1}, func(p VideoLayerPicture) error {
		if p.Index != n/2 || p.Layer != n%2 || p.Err != nil {
			t.Fatalf("picture %d: frame %d, layer %d, %v", n, p.Index, p.Layer, p.Err)
		}
		if !bytes.Equal(p.Samples, frames[p.Index]) || p.Width != 64 || p.SamplesPerPixel != 3 {
			t.Fatalf("picture %d is not frame %d", n, p.Index)
		}
		n++
		return nil
	})
	if err != nil || n != 16 {
		t.Fatalf("%d pictures, %v", n, err)
	}
	stop := errors.New("stop")
	if err := DecodeVideoLayers(context.Background(), layersStream(t, false), []int{1},
		func(VideoLayerPicture) error { return stop }); err != stop {
		t.Fatalf("an error of use came back as %v", err)
	}
}

// TestVideoLayersMVC: the two views of an H.264 MVC stream are listed; the
// base view decodes as DecodeVideo gives it, and each picture of the other
// view comes with Err wrapping ErrVideoNotDecoded and no samples.
func TestVideoLayersMVC(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "internal", "h264", "testdata", "mvc.264"))
	if err != nil {
		t.Fatal(err)
	}
	stream := func() VideoStream {
		return VideoStream{TransferSyntax: "1.2.840.10008.1.2.4.106", Data: bytes.NewReader(data), Size: int64(len(data))}
	}
	ls, err := VideoLayers(context.Background(), stream())
	if err != nil || len(ls) != 2 {
		t.Fatalf("%+v, %v", ls, err)
	}
	for i, kind := range []VideoLayerKind{LayerBase, LayerView} {
		l := ls[i]
		if l.ID != i || l.Kind != kind || l.ViewID != i || l.DependencyID != -1 || len(l.DependsOn) != 0 ||
			l.Width != 64 || l.Height != 48 || l.SamplesPerPixel != 3 || l.BitsStored != 8 {
			t.Errorf("layer %d: %+v", i, l)
		}
	}
	d, _ := VideoDecoderFor(stream().TransferSyntax)
	var frames [][]byte
	if err := d.DecodeVideo(context.Background(), stream(), func(f VideoFrame) error {
		frames = append(frames, bytes.Clone(f.Samples))
		return f.Err
	}); err != nil || len(frames) != 10 {
		t.Fatalf("DecodeVideo: %d frames, %v", len(frames), err)
	}
	n := 0
	err = DecodeVideoLayers(context.Background(), stream(), []int{0, 1}, func(p VideoLayerPicture) error {
		if p.Index != n/2 || p.Layer != n%2 {
			t.Fatalf("picture %d: frame %d, layer %d", n, p.Index, p.Layer)
		}
		switch {
		case p.Layer == 0 && (p.Err != nil || !bytes.Equal(p.Samples, frames[p.Index])):
			t.Fatalf("picture %d is not frame %d: %v", n, p.Index, p.Err)
		case p.Layer == 1 && (!errors.Is(p.Err, ErrVideoNotDecoded) || p.Samples != nil):
			t.Fatalf("picture %d of view 1: %v", n, p.Err)
		}
		n++
		return nil
	})
	if err != nil || n != 20 {
		t.Fatalf("%d pictures, %v", n, err)
	}
}

// TestVideoLayersOfAnotherDecoder: a registered decoder that does not
// decode layers lists the base layer alone, as its first frame says, and
// decodes only it.
func TestVideoLayersOfAnotherDecoder(t *testing.T) {
	t.Cleanup(func() { _ = RegisterVideoDecoder(testHEVCSyntax, nil) })
	if err := RegisterVideoDecoder(testHEVCSyntax, oneFrame{}); err != nil {
		t.Fatal(err)
	}
	s := layersStream(t, false)
	ls, err := VideoLayers(context.Background(), s)
	if err != nil || len(ls) != 1 || ls[0].Kind != LayerBase || ls[0].Width != 2 || ls[0].BitsStored != 8 {
		t.Fatalf("%+v, %v", ls, err)
	}
	n := 0
	if err := DecodeVideoLayers(context.Background(), s, []int{0}, func(p VideoLayerPicture) error {
		n++
		return nil
	}); err != nil || n != 1 {
		t.Fatalf("%d pictures, %v", n, err)
	}
	if err := DecodeVideoLayers(context.Background(), s, []int{1}, func(VideoLayerPicture) error {
		return nil
	}); err == nil {
		t.Fatal("layer 1 decoded by a decoder of the base layer alone")
	}
}

// oneFrame is a decoder of one frame of 2x1 RGB pixels.
type oneFrame struct{}

func (oneFrame) DecodeVideo(_ context.Context, _ VideoStream, use func(VideoFrame) error) error {
	return use(VideoFrame{Width: 2, Height: 1, Samples: make([]byte, 6), SamplesPerPixel: 3, BitsStored: 8})
}
