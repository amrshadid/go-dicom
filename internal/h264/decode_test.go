package h264

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// frameMD5 is the MD5 of a frame's planes cropped to its size, Y then Cb
// then Cr, as ffmpeg's framemd5 muxer hashes a raw frame.
func frameMD5(f *Frame) string {
	h := md5.New()
	for y := 0; y < f.Height; y++ {
		h.Write(f.Y[y*f.YStride : y*f.YStride+f.Width])
	}
	cw, ch := (f.Width+1)/2, (f.Height+1)/2
	if f.ChromaFormat == 1 {
		for _, p := range [][]uint8{f.Cb, f.Cr} {
			for y := 0; y < ch; y++ {
				h.Write(p[y*f.CStride : y*f.CStride+cw])
			}
		}
	} else {
		// ffmpeg gives a monochrome frame as 4:2:0 with chroma at 128.
		h.Write(bytes.Repeat([]byte{128}, 2*cw*ch))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// decodeMD5s decodes a stream and gives the MD5 of each frame in output
// order, "" for a frame that is inter coded.
func decodeMD5s(t *testing.T, data []byte) (sums []string) {
	t.Helper()
	err := Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
		if f.Index != len(sums) {
			t.Fatalf("frame %d came out as frame %d", len(sums), f.Index)
		}
		if f.Inter != nil {
			sums = append(sums, "")
			return nil
		}
		sums = append(sums, frameMD5(f))
		return nil
	})
	if err != nil {
		t.Fatalf("after %d frames: %v", len(sums), err)
	}
	return sums
}

// ffmpegMD5s gives the MD5 of each frame ffmpeg's H.264 decoder outputs.
func ffmpegMD5s(t *testing.T, path string) []string {
	t.Helper()
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	cmd := exec.Command(ffmpeg, "-v", "error", "-i", path,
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

// compareMD5s reports the frames where two decodings differ, skipping the
// inter frames of got; it returns the number of frames compared.
func compareMD5s(t *testing.T, got, want []string) int {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%d frames, the reference %d", len(got), len(want))
	}
	bad, compared := 0, 0
	for i := 0; i < min(len(got), len(want)); i++ {
		if got[i] == "" {
			continue
		}
		compared++
		if got[i] != want[i] {
			if bad < 5 {
				t.Errorf("frame %d: %s, the reference %s", i, got[i], want[i])
			}
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d frames differ", bad, compared)
	}
	return compared
}

// TestDecodeTestdata: every frame of the H.264 test streams, I, P and B,
// decodes to what ffmpeg decodes.
func TestDecodeTestdata(t *testing.T) {
	for _, name := range []string{"avc.264", "avc.ts", "avc.mp4", "inter-cavlc.264", "inter-cabac.264",
		"inter-mbaff.264", "inter-mbaff-cavlc.264"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "testdata", "video", name)
			if strings.HasPrefix(name, "inter-") {
				path = filepath.Join("testdata", name)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got := decodeMD5s(t, data)
			if len(got) < 6 || got[0] == "" {
				t.Fatalf("%d frames, the first %q", len(got), got[0])
			}
			if n := compareMD5s(t, got, ffmpegMD5s(t, path)); n != len(got) {
				t.Fatalf("%d of %d frames decoded", n, len(got))
			}
		})
	}
}
