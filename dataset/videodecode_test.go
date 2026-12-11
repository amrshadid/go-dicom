package dataset_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/testvideo"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/video"
)

// videoFrameBytes is the size of a decoded frame of the test streams:
// 64x48, RGB, 8 bits.
const videoFrameBytes = 64 * 48 * 3

// mpeg2Instance is a video instance holding an MPEG-2 test stream.
func mpeg2Instance(t *testing.T, name string) *dataset.Dataset {
	t.Helper()
	return testvideo.Instance(t, "1.2.3.4", testvideo.MPEG2MPML, testvideo.Stream(t, name), 3)
}

// TestDecodedPixelDataOfMPEG2: every frame of both MPEG-2 test streams
// decodes, the frames are the ones DecodeVideo gives, and each equals what
// ffmpeg decodes, converted to RGB by PS3.3 C.7.6.3.1.2's YBR_PARTIAL
// equations, within one level.
func TestDecodedPixelDataOfMPEG2(t *testing.T) {
	for _, name := range []string{"mpeg2.ts", "mpeg2.mpg"} {
		t.Run(name, func(t *testing.T) {
			ds := mpeg2Instance(t, name)
			px, err := ds.DecodedPixelData()
			if err != nil {
				t.Fatal(err)
			}
			if len(px) != 6*videoFrameBytes {
				t.Fatalf("%d bytes, want %d", len(px), 6*videoFrameBytes)
			}
			var frames [][]byte
			err = ds.DecodeVideo(nil, 0, func(i int, samples []byte) error {
				frames = append(frames, append([]byte(nil), samples...))
				return nil
			})
			if err != nil || len(frames) != 6 {
				t.Fatalf("DecodeVideo: %d frames, %v", len(frames), err)
			}
			if !bytes.Equal(bytes.Join(frames, nil), px) {
				t.Fatal("DecodeVideo and DecodedPixelData differ")
			}
			want := ffmpegRGB(t, filepath.Join(testvideo.Dir(), name), 64, 48)
			if len(want) != len(frames) {
				t.Fatalf("ffmpeg gives %d frames, we %d", len(want), len(frames))
			}
			for i := range frames {
				if d := maxLevelDiff(frames[i], want[i]); d > 1 {
					t.Errorf("frame %d differs from ffmpeg's by %d levels", i, d)
				}
			}
		})
	}
}

// ffmpegRGB decodes a stream with ffmpeg into its 4:2:0 planes, with the
// IDCT this module's decoder has, and converts each frame to RGB in
// floating point by the inverse of PS3.3 C.7.6.3.1.2's YBR_PARTIAL
// equations, the chroma repeated over the pixels it covers (the test
// streams are progressive).
func ffmpegRGB(t *testing.T, path string, w, h int) [][]byte {
	t.Helper()
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	out, err := exec.Command(ffmpeg, "-v", "error", "-cpuflags", "0", "-idct", "simple", "-i", path,
		"-map", "0:v:0", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "yuv420p", "-").Output()
	if err != nil {
		t.Fatalf("ffmpeg: %v", err)
	}
	size := w*h + 2*(w/2)*(h/2)
	var frames [][]byte
	for len(out) >= size {
		y, cb, cr := out[:w*h], out[w*h:w*h+w*h/4], out[w*h+w*h/4:size]
		rgb := make([]byte, w*h*3)
		for row := 0; row < h; row++ {
			for x := 0; x < w; x++ {
				l := 255.0 / 219 * (float64(y[row*w+x]) - 16)
				c := (row/2)*(w/2) + x/2
				u, v := float64(cb[c])-128, float64(cr[c])-128
				// PS3.3: Y = .2568R + .5041G + .0979B + 16,
				// Cb = -.1482R - .2910G + .4392B + 128,
				// Cr = .4392R - .3678G - .0714B + 128, inverted.
				r := l + 1.596027*v
				g := l - 0.391762*u - 0.812968*v
				b := l + 2.017232*u
				o := (row*w + x) * 3
				rgb[o], rgb[o+1], rgb[o+2] = level(r), level(g), level(b)
			}
		}
		frames = append(frames, rgb)
		out = out[size:]
	}
	return frames
}

func level(v float64) byte {
	return byte(math.Round(math.Min(255, math.Max(0, v))))
}

func maxLevelDiff(a, b []byte) int {
	if len(a) != len(b) {
		return 256
	}
	most := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		most = max(most, d, -d)
	}
	return most
}

// TestDecompressInPlaceOfMPEG2: the data set says RGB, Explicit VR Little
// Endian, once its video is decoded (PS3.5 8.2.7, note).
func TestDecompressInPlaceOfMPEG2(t *testing.T) {
	ds := mpeg2Instance(t, "mpeg2.ts")
	want, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	if err := ds.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		t.Fatal(err)
	}
	if ds.TransferSyntaxUID() != compress.ExplicitVRLittleEndian || info.PhotometricInterpretation != "RGB" ||
		info.PlanarConfiguration != 0 || info.NumberOfFrames != 6 {
		t.Fatalf("decompressed: %s, %+v", ds.TransferSyntaxUID(), info)
	}
	got, err := ds.RawPixelData()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("Pixel Data is not the decoded frames (%v)", err)
	}
}

// TestRenderFrameOfMPEG2: a rendered frame is the frame's RGB samples.
func TestRenderFrameOfMPEG2(t *testing.T) {
	ds := mpeg2Instance(t, "mpeg2.mpg")
	px, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []int{0, 5} {
		img, err := ds.RenderFrame(f, nil)
		if err != nil {
			t.Fatal(err)
		}
		frame := px[f*videoFrameBytes:]
		for y := 0; y < 48; y++ {
			for x := 0; x < 64; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				o := (y*64 + x) * 3
				if byte(r>>8) != frame[o] || byte(g>>8) != frame[o+1] || byte(b>>8) != frame[o+2] {
					t.Fatalf("frame %d pixel %d,%d: %v, want %v", f, x, y, img.At(x, y), frame[o:o+3])
				}
			}
		}
		if img.Bounds() != image.Rect(0, 0, 64, 48) {
			t.Fatalf("bounds %v", img.Bounds())
		}
	}
}

// TestDecodeVideoMonochrome: a MONOCHROME2 video decodes to its luma.
func TestDecodeVideoMonochrome(t *testing.T) {
	ds := mpeg2Instance(t, "mpeg2.ts")
	setUS(t, ds, tag.New(0x0028, 0x0002), 1)
	setCS(t, ds, tag.New(0x0028, 0x0004), "MONOCHROME2")
	px, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	if len(px) != 6*64*48 {
		t.Fatalf("%d bytes", len(px))
	}
}

// TestDecodeVideoRefusals: a data set that does not describe its stream
// is refused, and so is a syntax with no decoder, as ErrUndecodedSyntax.
func TestDecodeVideoRefusals(t *testing.T) {
	ds := mpeg2Instance(t, "mpeg2.ts")
	setIS(t, ds, tag.New(0x0028, 0x0008), "7")
	if _, err := ds.DecodedPixelData(); err == nil || !strings.Contains(err.Error(), "6 frames and Number of Frames is 7") {
		t.Errorf("seven frames said, six held: %v", err)
	}
	ds = mpeg2Instance(t, "mpeg2.ts")
	setIS(t, ds, tag.New(0x0028, 0x0008), "5")
	if _, err := ds.DecodedPixelData(); err == nil || !strings.Contains(err.Error(), "more frames") {
		t.Errorf("five frames said, six held: %v", err)
	}
	ds = mpeg2Instance(t, "mpeg2.ts")
	setUS(t, ds, tag.New(0x0028, 0x0010), 32)
	if _, err := ds.DecodedPixelData(); err == nil || !strings.Contains(err.Error(), "64x48") {
		t.Errorf("32 rows said, 48 held: %v", err)
	}
	avc := testvideo.Instance(t, "1.2.3.5", testvideo.MPEG4HP41, testvideo.Stream(t, "avc.ts"), 1)
	if _, err := avc.DecodedPixelData(); !errors.Is(err, dataset.ErrUndecodedSyntax) ||
		!errors.Is(err, video.ErrInterFrame) {
		t.Errorf("H.264 with inter frames: %v", err)
	}
	if err := dataset.NewDataset().DecodeVideo(nil, 0, nil); !errors.Is(err, dataset.ErrNotVideo) {
		t.Errorf("no video: %v", err)
	}
}

// TestDecodeVideoNotDecodedCoding: an H.264 video in a coding the module's
// decoder does not decode, 4:2:2 here, is refused from its headers as
// ErrUndecodedSyntax and compress.ErrVideoNotDecoded, naming the coding.
func TestDecodeVideoNotDecodedCoding(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	path := filepath.Join(t.TempDir(), "422.264")
	cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=64x48:rate=25",
		"-frames:v", "2", "-c:v", "libx264", "-pix_fmt", "yuv422p", "-profile:v", "high422",
		"-x264-params", "keyint=1", "-f", "h264", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg does not make it: %v: %s", err, out)
	}
	stream, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ds := testvideo.Instance(t, "1.2.3.6", testvideo.MPEG4HP41, stream, 1)
	testvideo.SetInt(t, ds, tag.New(0x0028, 0x0008), 2)
	_, err = ds.DecodedPixelData()
	if !errors.Is(err, dataset.ErrUndecodedSyntax) || !errors.Is(err, compress.ErrVideoNotDecoded) ||
		!strings.Contains(err.Error(), "chroma_format_idc 2") {
		t.Fatalf("%v", err)
	}
}

// TestDecodeVideoHEVCMain10: an H.265 video in HEVC/H.265 Main 10 Profile,
// whose data set says 16 bits allocated and 10 stored (PS3.5 8.2.11),
// decodes to 10-bit RGB, two bytes a sample, whether its stream is 10-bit
// or 8-bit, as the Main profile it allows too.
func TestDecodeVideoHEVCMain10(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	path := filepath.Join(t.TempDir(), "10.265")
	cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=64x48:rate=25",
		"-frames:v", "2", "-pix_fmt", "yuv420p10le", "-c:v", "libx265",
		"-x265-params", "log-level=error:keyint=1", "-f", "hevc", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg does not make it: %v: %s", err, out)
	}
	ten, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const main10 = "1.2.840.10008.1.2.4.108"
	for name, c := range map[string]struct {
		stream []byte
		frames int
	}{"10-bit": {ten, 2}, "8-bit": {testvideo.Stream(t, "hevc.265"), 6}} {
		ds := testvideo.Instance(t, "1.2.3.9", main10, c.stream, 1)
		testvideo.SetInt(t, ds, tag.New(0x0028, 0x0008), c.frames)
		testvideo.SetInt(t, ds, tag.New(0x0028, 0x0100), 16)
		testvideo.SetInt(t, ds, tag.New(0x0028, 0x0101), 10)
		testvideo.SetInt(t, ds, tag.New(0x0028, 0x0102), 9)
		n := 0
		err := ds.DecodeVideo(nil, 0, func(i int, samples []byte) error {
			n++
			if len(samples) != 64*48*3*2 {
				t.Fatalf("%s: frame %d is %d bytes", name, i, len(samples))
			}
			high := 0
			for j := 0; j < len(samples); j += 2 {
				v := int(samples[j]) | int(samples[j+1])<<8
				if v > 1023 {
					t.Fatalf("%s: frame %d: a sample of %d", name, i, v)
				}
				high = max(high, v)
			}
			if high < 1000 {
				t.Errorf("%s: frame %d: the brightest sample is %d, not near 1023", name, i, high)
			}
			return nil
		})
		if err != nil || n != c.frames {
			t.Errorf("%s: %d frames, then %v", name, n, err)
		}
	}
}

// TestDecodeVideoHEVCInterFrames: every frame of an H.265 video, the
// intra ones and the P and B frames predicted from them, decodes, one at a
// time and all in order, to what ffmpeg decodes.
func TestDecodeVideoHEVCInterFrames(t *testing.T) {
	for _, name := range []string{"hevc.ts", "hevc.mp4", "hevc.265"} {
		t.Run(name, func(t *testing.T) {
			ds := testvideo.Instance(t, "1.2.3.5", testvideo.HEVCMP51, testvideo.Stream(t, name), 1)
			frames, err := ds.OpenVideoFrames(context.Background(), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = frames.Close() }()
			want := ffmpegRGB(t, filepath.Join(testvideo.Dir(), name), 64, 48)
			for _, i := range []int{5, 1, 2, 0, 3, 4} {
				if err := frames.FrameError(i); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				got, err := frames.ReadFrame(i)
				if err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				if d := maxLevelDiff(got, want[i]); d > 1 {
					t.Errorf("frame %d differs from ffmpeg's by %d levels", i, d)
				}
			}
			n := 0
			err = ds.DecodeVideo(nil, 0, func(i int, samples []byte) error {
				if d := maxLevelDiff(samples, want[i]); d > 1 {
					t.Errorf("DecodeVideo: frame %d differs from ffmpeg's by %d levels", i, d)
				}
				n++
				return nil
			})
			if err != nil || n != 6 {
				t.Errorf("DecodeVideo: %d frames, then %v", n, err)
			}
		})
	}
}

// TestDecodeVideoInterFrames: the intra frames of an H.264 video decode,
// one at a time, to what ffmpeg decodes; each inter frame is refused with
// an error that names it and the frames around it that decode, and the
// frames after it still read.
func TestDecodeVideoInterFrames(t *testing.T) {
	for name, syntax := range map[string]string{"avc.ts": testvideo.MPEG4HP41, "avc.mp4": testvideo.MPEG4HP41,
		"avc.264": testvideo.MPEG4HP41} {
		t.Run(name, func(t *testing.T) {
			ds := testvideo.Instance(t, "1.2.3.5", syntax, testvideo.Stream(t, name), 1)
			frames, err := ds.OpenVideoFrames(context.Background(), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = frames.Close() }()
			want := ffmpegRGB(t, filepath.Join(testvideo.Dir(), name), 64, 48)
			// IBPIBP in output order: frames 0 and 3 are intra.
			inter := map[int][3]int{1: {'B', 0, 3}, 2: {'P', 0, 3}, 4: {'B', 3, -1}, 5: {'P', 3, -1}}
			for i := 0; i < 6; i++ {
				got, err := frames.ReadFrame(i)
				w, isInter := inter[i]
				if !isInter {
					if err != nil {
						t.Fatalf("frame %d: %v", i, err)
					}
					if d := maxLevelDiff(got, want[i]); d > 1 {
						t.Errorf("frame %d differs from ffmpeg's by %d levels", i, d)
					}
					continue
				}
				var e *video.InterFrameError
				if !errors.Is(err, video.ErrInterFrame) || !errors.Is(err, dataset.ErrUndecodedSyntax) ||
					!errors.As(err, &e) {
					t.Fatalf("frame %d: %v", i, err)
				}
				if e.Frame != i || int(e.Type) != w[0] || e.Previous != w[1] || e.Next != w[2] {
					t.Errorf("frame %d: %+v, want type %c between %d and %d", i, *e, w[0], w[1], w[2])
				}
			}
			n := 0
			err = ds.DecodeVideo(nil, 0, func(int, []byte) error { n++; return nil })
			if !errors.Is(err, video.ErrInterFrame) || n != 1 {
				t.Errorf("DecodeVideo: %d frames, then %v", n, err)
			}
		})
	}
}

// TestDecodeVideoStops: an error from use stops the decode and comes back
// as it is, and a done context stops it with the context's error.
func TestDecodeVideoStops(t *testing.T) {
	ds := mpeg2Instance(t, "mpeg2.ts")
	stop := errors.New("enough")
	n := 0
	err := ds.DecodeVideo(nil, 0, func(int, []byte) error {
		n++
		if n == 2 {
			return stop
		}
		return nil
	})
	if err != stop || n != 2 {
		t.Fatalf("%d frames, %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ds.DecodedPixelDataContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("a done context: %v", err)
	}
}

// TestRegisteredVideoDecoder: a decoder registered for a syntax is the one
// the pixel path uses.
func TestRegisteredVideoDecoder(t *testing.T) {
	t.Cleanup(func() { _ = compress.RegisterVideoDecoder(testvideo.MPEG4HP41, nil) })
	if err := compress.RegisterVideoDecoder(testvideo.MPEG4HP41, grayVideo{}); err != nil {
		t.Fatal(err)
	}
	avc := testvideo.Instance(t, "1.2.3.5", testvideo.MPEG4HP41, testvideo.Stream(t, "avc.ts"), 1)
	px, err := avc.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	if len(px) != 6*videoFrameBytes || px[0] != 7 || px[len(px)-1] != 7 {
		t.Fatalf("%d bytes, first %d", len(px), px[0])
	}
}

// grayVideo is a decoder of six frames of 64x48 whose samples are all 7.
type grayVideo struct{}

func (grayVideo) DecodeVideo(ctx context.Context, s compress.VideoStream, use func(compress.VideoFrame) error) error {
	frame := bytes.Repeat([]byte{7}, videoFrameBytes)
	for i := 0; i < 6; i++ {
		if err := use(compress.VideoFrame{Index: i, Width: 64, Height: 48, Samples: frame,
			SamplesPerPixel: 3, BitsStored: 8}); err != nil {
			return err
		}
	}
	return nil
}

func setUS(t *testing.T, ds *dataset.Dataset, tg tag.Tag, v uint16) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, dataelem.US, v)); err != nil {
		t.Fatal(err)
	}
}

func setCS(t *testing.T, ds *dataset.Dataset, tg tag.Tag, v string) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, dataelem.CS, v)); err != nil {
		t.Fatal(err)
	}
}

func setIS(t *testing.T, ds *dataset.Dataset, tg tag.Tag, v string) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, dataelem.IS, v)); err != nil {
		t.Fatal(err)
	}
}
