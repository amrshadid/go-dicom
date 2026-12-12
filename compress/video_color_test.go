package compress

import (
	"bytes"
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// Every matrix converts as ITU-T H.273's equations do, worked in floating
// point: within one level at 8 bits.
func TestYUVMatrixFollowsH273(t *testing.T) {
	for _, tc := range []struct {
		matrix int
		kr, kb float64
	}{{1, 0.2126, 0.0722}, {2, 0.299, 0.114}, {4, 0.30, 0.11}, {5, 0.299, 0.114}, {6, 0.299, 0.114},
		{7, 0.212, 0.087}, {9, 0.2627, 0.0593}} {
		for _, full := range []bool{false, true} {
			m := yuvMatrixFor(tc.matrix, full)
			for y := 0; y < 256; y += 5 {
				for c := 0; c < 256; c += 7 {
					cb, cr := c, 255-c
					yp, pb, pr := (float64(y)-16)/219, (float64(cb)-128)/224, (float64(cr)-128)/224
					if full {
						yp, pb, pr = float64(y)/255, (float64(cb)-128)/255, (float64(cr)-128)/255
					}
					kg := 1 - tc.kr - tc.kb
					want := [3]float64{
						yp + 2*(1-tc.kr)*pr,
						yp - 2*tc.kb*(1-tc.kb)/kg*pb - 2*tc.kr*(1-tc.kr)/kg*pr,
						yp + 2*(1-tc.kb)*pb,
					}
					r, g, b := m.rgb8(uint8(y), uint8(cb), uint8(cr))
					for i, got := range [3]uint8{r, g, b} {
						ref := math.Round(math.Min(math.Max(want[i]*255, 0), 255))
						if math.Abs(float64(got)-ref) > 1 {
							t.Fatalf("matrix %d full %v: Y %d Cb %d Cr %d gives %d %d %d, H.273 %.0f",
								tc.matrix, full, y, cb, cr, r, g, b, want[i]*255)
						}
					}
				}
			}
		}
	}
	// Identity (GBR) and YCgCo, full range.
	id := yuvMatrixFor(0, true)
	if r, g, b := id.rgb8(10, 20, 30); r != 30 || g != 10 || b != 20 {
		t.Errorf("identity gives %d %d %d, want 30 10 20", r, g, b)
	}
	co := yuvMatrixFor(8, true)
	// Y 100, Cg +10, Co +20: R = 100-10+20, G = 100+10, B = 100-10-20.
	if r, g, b := co.rgb8(100, 138, 148); r != 110 || g != 110 || b != 70 {
		t.Errorf("YCgCo gives %d %d %d, want 110 110 70", r, g, b)
	}
}

// The frames of an H.264 or H.265 stream are converted by the matrix and
// range its video usability information gives, and those of an MPEG-2
// stream by its sequence display extension's matrix, as FFmpeg converts them:
// BT.709 differed from FFmpeg by up to 42 levels when every stream was
// taken as BT.601, and full range by 19.
func TestVideoColorFollowsTheStream(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	for _, codec := range []struct{ name, syntax, encoder, params, format string }{
		{"h264", "1.2.840.10008.1.2.4.102", "libx264", "-x264-params", "h264"},
		{"hevc", "1.2.840.10008.1.2.4.107", "libx265", "-x265-params", "hevc"},
		{"mpeg2", "1.2.840.10008.1.2.4.100", "mpeg2video", "", "mpeg2video"},
	} {
		for _, color := range []struct{ name, space, rng string }{
			{"bt601", "smpte170m", "tv"}, {"bt709", "bt709", "tv"}, {"bt709-full", "bt709", "pc"}, {"bt2020", "bt2020nc", "tv"},
		} {
			if codec.encoder == "mpeg2video" && color.rng == "pc" {
				continue // MPEG-2 has no full range
			}
			t.Run(codec.name+"/"+color.name, func(t *testing.T) {
				dir := t.TempDir()
				stream, rgb := filepath.Join(dir, "s."+codec.format), filepath.Join(dir, "s.rgb")
				args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=64x48:rate=25",
					"-frames:v", "1", "-pix_fmt", "yuv420p", "-colorspace", color.space, "-color_primaries", "bt709",
					"-color_trc", "bt709", "-color_range", color.rng, "-c:v", codec.encoder}
				if codec.encoder == "libx265" {
					args = append(args, codec.params, "log-level=error")
				}
				args = append(args, "-f", codec.format, stream)
				if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
					t.Skipf("ffmpeg does not make it: %v: %s", err, out)
				}
				if out, err := exec.Command(ffmpeg, "-v", "error", "-y", "-i", stream,
					"-sws_flags", "accurate_rnd+full_chroma_int+neighbor", "-pix_fmt", "rgb24", "-f", "rawvideo", rgb).CombinedOutput(); err != nil {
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
				d, _ := VideoDecoderFor(codec.syntax)
				s := VideoStream{TransferSyntax: codec.syntax, Data: bytes.NewReader(data), Size: int64(len(data))}
				n := 0
				err = d.DecodeVideo(context.Background(), s, func(f VideoFrame) error {
					n++
					if f.Err != nil || len(f.Samples) != len(want) {
						t.Fatalf("frame: %v, %d samples, FFmpeg %d", f.Err, len(f.Samples), len(want))
					}
					worst := 0
					for i := range want {
						worst = max(worst, max(int(f.Samples[i])-int(want[i]), int(want[i])-int(f.Samples[i])))
					}
					if worst > 3 {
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
}
