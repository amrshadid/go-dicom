package compress

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

const testMPEG2Syntax = "1.2.840.10008.1.2.4.100"

func TestPartialToRGB(t *testing.T) {
	for _, c := range []struct {
		y, cb, cr uint8
		r, g, b   uint8
	}{
		{16, 128, 128, 0, 0, 0},
		{235, 128, 128, 255, 255, 255},
		{126, 128, 128, 128, 128, 128},
		// PS3.3 C.7.6.3.1.2's equations of pure red, green and blue,
		// rounded: Y 82, Cb 90, Cr 240 and so on.
		{82, 90, 240, 255, 0, 0},
		{145, 54, 34, 0, 255, 0},
		{41, 240, 110, 0, 0, 255},
		// Out of range both ways is clamped.
		{0, 128, 128, 0, 0, 0},
		{255, 128, 128, 255, 255, 255},
	} {
		r, g, b := partialToRGB(c.y, c.cb, c.cr)
		if absDiff(r, c.r) > 1 || absDiff(g, c.g) > 1 || absDiff(b, c.b) > 1 {
			t.Errorf("partialToRGB(%d, %d, %d) = %d %d %d, want %d %d %d within 1",
				c.y, c.cb, c.cr, r, g, b, c.r, c.g, c.b)
		}
	}
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// TestYUVToSamplesInterlaced: a luma row of an interlaced 4:2:0 frame takes
// its chroma from a chroma row of its own field.
func TestYUVToSamplesInterlaced(t *testing.T) {
	const w, h = 2, 8
	y := bytes.Repeat([]byte{126}, w*h)
	cb := make([]byte, 1*4)
	cr := make([]byte, 1*4)
	for i := range cb {
		cb[i], cr[i] = 128, byte(100+10*i)
	}
	want := map[bool][]int{
		true:  {0, 0, 1, 1, 2, 2, 3, 3},
		false: {0, 1, 0, 1, 2, 3, 2, 3},
	}
	for _, progressive := range []bool{true, false} {
		out := make([]byte, w*h*3)
		yuvToSamples(out, w, h, 3, y, w, cb, cr, 1, 1, progressive, &bt601Limited)
		for row, c := range want[progressive] {
			r, _, _ := partialToRGB(126, 128, cr[c])
			if out[row*w*3] != r {
				t.Errorf("progressive %v: row %d has the chroma of another row", progressive, row)
			}
		}
	}
}

func TestVideoDecoderFor(t *testing.T) {
	if _, ok := VideoDecoderFor(testMPEG2Syntax); !ok {
		t.Fatal("no MPEG-2 decoder")
	}
	if d, ok := VideoDecoderFor("1.2.840.10008.1.2.4.102"); !ok || d != (VideoDecoder)(h264VideoDecoder{}) {
		t.Fatal("no H.264 decoder")
	}
	if d, ok := VideoDecoderFor("1.2.840.10008.1.2.4.107"); !ok || d != (VideoDecoder)(hevcVideoDecoder{}) {
		t.Fatal("no HEVC decoder")
	}
	if err := RegisterVideoDecoder(ExplicitVRLittleEndian, mpeg2VideoDecoder{}); err == nil {
		t.Fatal("registered a decoder for a syntax that is not video")
	}
	const syntax = "1.2.840.10008.1.2.4.101"
	t.Cleanup(func() {
		videoDecoders.Lock()
		delete(videoDecoders.m, syntax)
		videoDecoders.Unlock()
	})
	mine := stubVideoDecoder{}
	if err := RegisterVideoDecoder(syntax, mine); err != nil {
		t.Fatal(err)
	}
	if d, ok := VideoDecoderFor(syntax); !ok || d != (VideoDecoder)(mine) {
		t.Fatal("the registered decoder is not the one used")
	}
	if err := RegisterVideoDecoder(syntax, nil); err != nil {
		t.Fatal(err)
	}
	if d, ok := VideoDecoderFor(syntax); !ok || d != (VideoDecoder)(mpeg2VideoDecoder{}) {
		t.Fatal("taking the registered decoder back did not leave this module's")
	}
}

type stubVideoDecoder struct{}

func (stubVideoDecoder) DecodeVideo(context.Context, VideoStream, func(VideoFrame) error) error {
	return nil
}

// TestMPEG2VideoDecoder decodes the MPEG-2 test stream to RGB and to luma,
// and stops when the callback says so.
func TestMPEG2VideoDecoder(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "testdata", "video", "mpeg2.mpg"))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := VideoDecoderFor(testMPEG2Syntax)
	for _, mono := range []bool{false, true} {
		s := VideoStream{TransferSyntax: testMPEG2Syntax, Data: bytes.NewReader(data), Size: int64(len(data)), Monochrome: mono}
		n := 0
		err := d.DecodeVideo(context.Background(), s, func(f VideoFrame) error {
			spp := 3
			if mono {
				spp = 1
			}
			if f.Index != n || f.Width != 64 || f.Height != 48 || f.SamplesPerPixel != spp ||
				f.BitsStored != 8 || len(f.Samples) != 64*48*spp {
				t.Fatalf("frame %d: %+v", n, f)
			}
			n++
			return nil
		})
		if err != nil || n != 6 {
			t.Fatalf("monochrome %v: %d frames, %v", mono, n, err)
		}
	}
	stop := errors.New("stop")
	s := VideoStream{TransferSyntax: testMPEG2Syntax, Data: bytes.NewReader(data), Size: int64(len(data))}
	if err := d.DecodeVideo(context.Background(), s, func(VideoFrame) error { return stop }); err != stop {
		t.Fatalf("the callback's error came back as %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.DecodeVideo(ctx, s, func(VideoFrame) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("a done context gave %v", err)
	}
}

// TestPartialToRGBDepth: at 8 bits it is partialToRGB, and at 10 the same
// conversion with every level scaled by four.
func TestPartialToRGBDepth(t *testing.T) {
	for y := 0; y < 256; y += 3 {
		for c := 0; c < 256; c += 5 {
			r, g, b := partialToRGB(uint8(y), uint8(c), uint8(255-c))
			r16, g16, b16 := partialToRGBDepth(int32(y), int32(c), int32(255-c), 8)
			if uint16(r) != r16 || uint16(g) != g16 || uint16(b) != b16 {
				t.Fatalf("%d %d: %d %d %d at 8 bits, partialToRGB %d %d %d", y, c, r16, g16, b16, r, g, b)
			}
			r10, g10, b10 := partialToRGBDepth(int32(y)<<2, int32(c)<<2, int32(255-c)<<2, 10)
			for _, p := range [][2]int{{int(r), int(r10)}, {int(g), int(g10)}, {int(b), int(b10)}} {
				if d := p[1] - 4*p[0]; d < -4 || d > 4 || p[1] > 1023 {
					t.Fatalf("%d %d: %d %d %d at 10 bits, %d %d %d at 8", y, c, r10, g10, b10, r, g, b)
				}
			}
		}
	}
}

// TestH264VideoDecoder decodes every frame of the H.264 test stream, its
// B and P frames too, to RGB and to luma.
func TestH264VideoDecoder(t *testing.T) {
	const syntax = "1.2.840.10008.1.2.4.102"
	data, err := os.ReadFile(filepath.Join("..", "testdata", "video", "avc.264"))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := VideoDecoderFor(syntax)
	for _, mono := range []bool{false, true} {
		s := VideoStream{TransferSyntax: syntax, Data: bytes.NewReader(data), Size: int64(len(data)), Monochrome: mono}
		spp := 3
		if mono {
			spp = 1
		}
		n := 0
		err := d.DecodeVideo(context.Background(), s, func(f VideoFrame) error {
			defer func() { n++ }()
			if f.Index != n || f.Err != nil || f.Width != 64 || f.Height != 48 || f.SamplesPerPixel != spp ||
				f.BitsStored != 8 || len(f.Samples) != 64*48*spp {
				t.Fatalf("frame %d: %+v", n, f)
			}
			return nil
		})
		if err != nil || n != 6 {
			t.Fatalf("monochrome %v: %d frames, %v", mono, n, err)
		}
	}
}

// TestHEVCVideoDecoder decodes every frame of the H.265 test stream, its
// two intra frames and four inter ones, to RGB and to luma, and a 10-bit
// stream to two bytes a sample.
func TestHEVCVideoDecoder(t *testing.T) {
	const syntax = "1.2.840.10008.1.2.4.107"
	data, err := os.ReadFile(filepath.Join("..", "testdata", "video", "hevc.265"))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := VideoDecoderFor(syntax)
	for _, mono := range []bool{false, true} {
		s := VideoStream{TransferSyntax: syntax, Data: bytes.NewReader(data), Size: int64(len(data)), Monochrome: mono}
		spp := 3
		if mono {
			spp = 1
		}
		n := 0
		err := d.DecodeVideo(context.Background(), s, func(f VideoFrame) error {
			defer func() { n++ }()
			if f.Index != n {
				t.Fatalf("frame %d came as %d", n, f.Index)
			}
			if f.Err != nil {
				t.Fatalf("frame %d: %v", n, f.Err)
			}
			if f.Width != 64 || f.Height != 48 || f.SamplesPerPixel != spp ||
				f.BitsStored != 8 || len(f.Samples) != 64*48*spp {
				t.Fatalf("frame %d: %+v", n, f)
			}
			return nil
		})
		if err != nil || n != 6 {
			t.Fatalf("monochrome %v: %d frames, %v", mono, n, err)
		}
	}

	path := filepath.Join(t.TempDir(), "10.hevc")
	cmd := exec.Command(outsidetools.FFmpeg(t, "ffmpeg"), "-v", "error", "-y", "-f", "lavfi",
		"-i", "testsrc2=size=64x48:rate=25", "-frames:v", "1", "-pix_fmt", "yuv420p10le",
		"-c:v", "libx265", "-x265-params", "log-level=error", "-f", "hevc", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg does not make it: %v: %s", err, out)
	}
	if data, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	for _, spp := range []int{1, 3} {
		s := VideoStream{TransferSyntax: syntax, Data: bytes.NewReader(data), Size: int64(len(data)), Monochrome: spp == 1}
		n := 0
		err := d.DecodeVideo(context.Background(), s, func(f VideoFrame) error {
			n++
			if f.Err != nil || f.BitsStored != 10 || f.SamplesPerPixel != spp || len(f.Samples) != 64*48*spp*2 {
				t.Fatalf("%d samples a pixel: %+v", spp, f.Err)
			}
			for i := 0; i < len(f.Samples); i += 2 {
				if v := int(f.Samples[i]) | int(f.Samples[i+1])<<8; v > 1023 {
					t.Fatalf("sample %d is %d", i/2, v)
				}
			}
			return nil
		})
		if err != nil || n != 1 {
			t.Fatalf("%d frames, %v", n, err)
		}
	}
}

// TestHEVCVideoDecoderChromaFormats decodes H.265 frames of 4:2:2 and
// 4:4:4, at 8 and 10 bits, to RGB, and checks every sample against
// FFmpeg's conversion of the same frame, within the rounding of two
// different conversions.
func TestHEVCVideoDecoderChromaFormats(t *testing.T) {
	const syntax = "1.2.840.10008.1.2.4.107"
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	d, _ := VideoDecoderFor(syntax)
	for _, pixfmt := range []string{"yuv422p", "yuv444p", "yuv422p10le", "yuv444p10le"} {
		t.Run(pixfmt, func(t *testing.T) {
			dir := t.TempDir()
			stream, rgb := filepath.Join(dir, "s.hevc"), filepath.Join(dir, "s.rgb")
			cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi",
				"-i", "testsrc2=size=64x48:rate=25", "-frames:v", "1", "-pix_fmt", pixfmt,
				"-c:v", "libx265", "-x265-params", "log-level=error", "-f", "hevc", stream)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("ffmpeg does not make it: %v: %s", err, out)
			}
			deep := pixfmt[len(pixfmt)-2:] == "le"
			out := "rgb24"
			if deep {
				out = "rgb48le"
			}
			cmd = exec.Command(ffmpeg, "-v", "error", "-y", "-i", stream, "-sws_flags", "accurate_rnd+full_chroma_int+neighbor",
				"-pix_fmt", out, "-f", "rawvideo", rgb)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, out)
			}
			want, err := os.ReadFile(rgb)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(stream)
			if err != nil {
				t.Fatal(err)
			}
			s := VideoStream{TransferSyntax: syntax, Data: bytes.NewReader(data), Size: int64(len(data))}
			n := 0
			err = d.DecodeVideo(context.Background(), s, func(f VideoFrame) error {
				n++
				if f.Err != nil || f.SamplesPerPixel != 3 || f.Width != 64 || f.Height != 48 {
					t.Fatalf("%+v", f.Err)
				}
				worst := 0
				for i := range 64 * 48 * 3 {
					got, ref := int(f.Samples[i]), int(want[i])
					if deep {
						got = int(f.Samples[2*i]) | int(f.Samples[2*i+1])<<8
						ref = (int(want[2*i]) | int(want[2*i+1])<<8) >> 6
					}
					worst = max(worst, max(got-ref, ref-got))
				}
				if limit := map[bool]int{false: 3, true: 12}[deep]; worst > limit {
					t.Errorf("a sample is %d from FFmpeg's", worst)
				}
				return nil
			})
			if err != nil || n != 1 {
				t.Fatalf("%d frames, %v", n, err)
			}
		})
	}
}
