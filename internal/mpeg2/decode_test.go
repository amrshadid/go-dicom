package mpeg2

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// frameMD5 is the MD5 of a frame's planes cropped to its size, Y then Cb
// then Cr, as ffmpeg's framemd5 muxer hashes a raw frame.
func frameMD5(f *Frame) string {
	h := md5.New()
	cw, ch := f.Width, f.Height
	switch f.ChromaFormat {
	case 1:
		cw, ch = (f.Width+1)/2, (f.Height+1)/2
	case 2:
		cw = (f.Width + 1) / 2
	}
	for y := 0; y < f.Height; y++ {
		h.Write(f.Y[y*f.YStride : y*f.YStride+f.Width])
	}
	for _, p := range [][]uint8{f.Cb, f.Cr} {
		for y := 0; y < ch; y++ {
			h.Write(p[y*f.CStride : y*f.CStride+cw])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// decodeMD5s decodes a stream and gives the MD5 of each frame decoded, and
// the number of frames output as missing.
func decodeMD5s(t *testing.T, data []byte) (sums []string, missing int) {
	t.Helper()
	err := Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
		if f.Missing {
			missing++
			return nil
		}
		sums = append(sums, frameMD5(f))
		return nil
	})
	if err != nil {
		t.Fatalf("after %d frames: %v", len(sums), err)
	}
	return sums, missing
}

// ffmpegMD5s runs ffmpeg's MPEG-2 decoder with its simple IDCT and no
// processor-specific code, and gives the MD5 of each frame it outputs, every
// one once.
func ffmpegMD5s(t *testing.T, path string) []string {
	t.Helper()
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	cmd := exec.Command(ffmpeg, "-v", "error", "-cpuflags", "0", "-idct", "simple", "-i", path,
		"-map", "0:v:0", "-fps_mode", "passthrough", "-f", "framemd5", "-")
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, errs.String())
	}
	var sums []string
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		f := strings.Split(line, ",")
		sums = append(sums, strings.TrimSpace(f[len(f)-1]))
	}
	return sums
}

// compareMD5s reports the frames where two decodings differ.
func compareMD5s(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%d frames, the reference %d", len(got), len(want))
	}
	bad := 0
	for i := 0; i < min(len(got), len(want)); i++ {
		if got[i] != want[i] {
			if bad < 5 {
				t.Errorf("frame %d: %s, the reference %s", i, got[i], want[i])
			}
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d frames differ", bad, min(len(got), len(want)))
	}
}

// TestDecodeTestdata: every frame of the MPEG-2 test streams decodes to what
// ffmpeg decodes, sample for sample.
func TestDecodeTestdata(t *testing.T) {
	for _, name := range []string{"mpeg2.ts", "mpeg2.mpg"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "testdata", "video", name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, missing := decodeMD5s(t, data)
			if len(got) != 6 || missing != 0 {
				t.Fatalf("%d frames and %d missing, want 6 and 0", len(got), missing)
			}
			compareMD5s(t, got, ffmpegMD5s(t, path))
		})
	}
}

// rawFrame is a frame's planes cropped to its size, Y then Cb then Cr.
func rawFrame(f *Frame) []byte {
	cw, ch := f.Width, f.Height
	switch f.ChromaFormat {
	case 1:
		cw, ch = (f.Width+1)/2, (f.Height+1)/2
	case 2:
		cw = (f.Width + 1) / 2
	}
	out := make([]byte, 0, f.Width*f.Height+2*cw*ch)
	for y := 0; y < f.Height; y++ {
		out = append(out, f.Y[y*f.YStride:y*f.YStride+f.Width]...)
	}
	for _, p := range [][]uint8{f.Cb, f.Cr} {
		for y := 0; y < ch; y++ {
			out = append(out, p[y*f.CStride:y*f.CStride+cw]...)
		}
	}
	return out
}

// decodeRaw decodes a stream, with the reference IDCT when ref is set, and
// gives each frame decoded raw.
func decodeRaw(t *testing.T, data []byte, ref bool) (frames [][]byte) {
	t.Helper()
	d := newDecoder(context.Background(), func(f *Frame) error {
		if !f.Missing {
			frames = append(frames, rawFrame(f))
		}
		return nil
	})
	if ref {
		d.put, d.add = refPut, refAdd
	}
	if err := d.run(bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatalf("after %d frames: %v", len(frames), err)
	}
	return frames
}

// mssgVar names the MSSG reference decoder, mpeg2decode of ISO/IEC TR
// 13818-5; scripts/tools/install-mpeg2decode.sh builds it.
const mssgVar = "GODICOM_MPEG2DECODE"

// mssgRaw decodes a stream with mpeg2decode and its reference IDCT, and
// gives each frame raw.
func mssgRaw(t *testing.T, path string) [][]byte {
	t.Helper()
	bin := os.Getenv(mssgVar)
	if bin == "" {
		t.Skipf("set %s to the MSSG mpeg2decode to compare with it", mssgVar)
	}
	dir := t.TempDir()
	cmd := exec.Command(bin, "-b", path, "-r", "-f", "-q", "-o0", filepath.Join(dir, "f%d"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mpeg2decode: %v: %s", err, out)
	}
	var frames [][]byte
	for i := 0; ; i++ {
		var frame []byte
		for _, ext := range []string{".Y", ".U", ".V"} {
			b, err := os.ReadFile(filepath.Join(dir, "f"+strconv.Itoa(i)+ext))
			if err != nil {
				return frames
			}
			frame = append(frame, b...)
		}
		frames = append(frames, frame)
	}
}

// ffmpegRaw decodes a stream with ffmpeg as ffmpegMD5s does and gives each
// frame raw, frames of size bytes.
func ffmpegRaw(t *testing.T, path string, size int) [][]byte {
	t.Helper()
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	cmd := exec.Command(ffmpeg, "-v", "error", "-cpuflags", "0", "-idct", "simple", "-i", path,
		"-map", "0:v:0", "-fps_mode", "passthrough", "-f", "rawvideo", "-")
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, errs.String())
	}
	var frames [][]byte
	for b := out.Bytes(); len(b) >= size && size > 0; b = b[size:] {
		frames = append(frames, b[:size])
	}
	return frames
}

// sampleDiff counts the samples where two frames differ and the largest
// difference.
func sampleDiff(a, b []byte) (n, most int) {
	for i := range min(len(a), len(b)) {
		if d := int(a[i]) - int(b[i]); d != 0 {
			n++
			most = max(most, d, -d)
		}
	}
	return n, most
}
