package dataset_test

import (
	"bytes"
	"context"
	"runtime"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
)

// TestVideoFrames: frames read in any order are the decoded frames, a
// frame that is not there is refused, and nothing is read once closed.
func TestVideoFrames(t *testing.T) {
	ds := mpeg2Instance(t, "mpeg2.mpg")
	px, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	frames, err := ds.OpenVideoFrames(context.Background(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if frames.Frames() != 6 || frames.Dataset().TransferSyntaxUID() != compress.ExplicitVRLittleEndian {
		t.Fatalf("%d frames in %s", frames.Frames(), frames.Dataset().TransferSyntaxUID())
	}
	for _, i := range []int{0, 1, 5, 5, 2, 3, 0, 4} {
		got, err := frames.ReadFrame(i)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, px[i*videoFrameBytes:(i+1)*videoFrameBytes]) {
			t.Fatalf("frame %d is not the decoded frame", i)
		}
	}
	part := make([]byte, 10)
	if err := frames.ReadFrameBytes(3, 100, part); err != nil || !bytes.Equal(part, px[3*videoFrameBytes+100:][:10]) {
		t.Fatalf("ReadFrameBytes: %v", err)
	}
	if _, err := frames.ReadFrame(6); err == nil {
		t.Error("frame 6 of 6 read")
	}
	if err := frames.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := frames.ReadFrame(1); err == nil {
		t.Error("read after Close")
	}
}

// TestVideoFramesLetGo: a reader closed with its decoder paused mid-stream
// leaves no goroutine behind.
func TestVideoFramesLetGo(t *testing.T) {
	ds := mpeg2Instance(t, "mpeg2.ts")
	before := runtime.NumGoroutine()
	for range 20 {
		frames, err := ds.OpenVideoFrames(context.Background(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := frames.ReadFrame(2); err != nil {
			t.Fatal(err)
		}
		_ = frames.Close()
	}
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("%d goroutines before, %d after", before, after)
	}
}
