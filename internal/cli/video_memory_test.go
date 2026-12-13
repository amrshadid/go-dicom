package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/testvideo"
	"github.com/amrshadid/go-dicom/tag"
)

// videoMemoryBound is what converting one frame of a 1920x1080 MPEG-2
// video may add to the heap: the decoder's three frames of 4:2:0 at
// 1920x1088 (9.4 MB), the frame converted to RGB and the copy VideoFrames
// keeps (6.2 MB each), the picture being encoded and the reader's buffers.
// The stream itself, over 100 MB here, is read where it lies in the file.
const videoMemoryBound = 64 << 20

// TestConvertFrameOfAVideoStreams: convert --frame N of a large MPEG-2
// video holds about one frame and the decoder's state, not the file.
func TestConvertFrameOfAVideoStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("makes a stream of over 100 MB")
	}
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	dir := t.TempDir()
	const frames = 30
	stream := filepath.Join(dir, "big.m2v")
	// Noise at the finest quantiser makes about 4 MB a frame.
	out, err := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi",
		"-i", "testsrc2=size=1920x1080:rate=25,noise=alls=60:allf=t", "-frames:v", "30",
		"-c:v", "mpeg2video", "-qscale:v", "1", "-qmin", "1", "-g", "15", "-bf", "2", "-intra_vlc", "1",
		"-f", "mpeg2video", stream).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	in := filepath.Join(dir, "video.dcm")
	size := func() int64 {
		data, err := os.ReadFile(stream)
		if err != nil {
			t.Fatal(err)
		}
		ds := testvideo.Instance(t, "1.2.3.72", testvideo.MPEG2MPML, data, 1)
		testvideo.SetInt(t, ds, tag.New(0x0028, 0x0010), 1080)
		testvideo.SetInt(t, ds, tag.New(0x0028, 0x0011), 1920)
		testvideo.SetInt(t, ds, tag.New(0x0028, 0x0008), frames)
		file := testvideo.File(t, ds)
		if err := os.WriteFile(in, file, 0o644); err != nil {
			t.Fatal(err)
		}
		return int64(len(file))
	}()
	if size < 100<<20 {
		t.Fatalf("the file is %d bytes; the test needs more than 100 MB", size)
	}

	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak atomic.Uint64
	done := make(chan struct{})
	go func() {
		var m runtime.MemStats
		for {
			select {
			case <-done:
				return
			case <-time.After(2 * time.Millisecond):
			}
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > peak.Load() {
				peak.Store(m.HeapAlloc)
			}
		}
	}()
	err = NewConvertCommand().Execute([]string{in, filepath.Join(dir, "last.png"), "--frame", "30"})
	close(done)
	if err != nil {
		t.Fatal(err)
	}
	grew := int64(peak.Load()) - int64(base.HeapAlloc)
	t.Logf("a file of %d MB; the heap grew by at most %d MB", size>>20, grew>>20)
	if grew > videoMemoryBound {
		t.Errorf("the heap grew by %d bytes converting one frame; the bound is %d", grew, videoMemoryBound)
	}
}
