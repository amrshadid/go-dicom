package h264

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// frameMD5 is the MD5 of a frame as writeFrame writes it.
func frameMD5(f *Frame) string {
	h := md5.New()
	writeFrame(h, f)
	return hex.EncodeToString(h.Sum(nil))
}

// writeFrame writes a frame's planes cropped to its size, Y then Cb then
// Cr, as ffmpeg writes a raw frame: a byte a sample at 8 bits, two
// little-endian bytes deeper.
func writeFrame(h io.Writer, f *Frame) {
	wide := f.BitDepth > 8 || f.ChromaFormat != 0 && f.BitDepthChroma > 8
	var buf []byte
	put := func(row []uint16) {
		buf = buf[:0]
		for _, v := range row {
			if wide {
				buf = append(buf, byte(v), byte(v>>8))
			} else {
				buf = append(buf, byte(v))
			}
		}
		_, _ = h.Write(buf)
	}
	for y := 0; y < f.Height; y++ {
		put(f.Y[y*f.YStride : y*f.YStride+f.Width])
	}
	cw, ch := chromaSize(f)
	if f.ChromaFormat != 0 {
		for _, p := range [][]uint16{f.Cb, f.Cr} {
			for y := 0; y < ch; y++ {
				put(p[y*f.CStride : y*f.CStride+cw])
			}
		}
	} else {
		// ffmpeg gives a monochrome frame as 4:2:0 with chroma at the
		// middle of the range.
		mid := make([]uint16, 2*cw*ch)
		for i := range mid {
			mid[i] = 1 << (f.BitDepth - 1)
		}
		put(mid)
	}
}

// chromaSize is the size of a frame's chroma planes: of 4:2:0 for
// monochrome, as ffmpeg and the reference decoder write it.
func chromaSize(f *Frame) (w, h int) {
	switch f.ChromaFormat {
	case 2:
		return (f.Width + 1) / 2, f.Height
	case 3:
		return f.Width, f.Height
	}
	return (f.Width + 1) / 2, (f.Height + 1) / 2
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
		"inter-mbaff.264", "inter-mbaff-cavlc.264", "inter-high10.264",
		"inter-high422.264", "inter-high422-cavlc.264", "inter-high444.264", "inter-lossless.264"} {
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

// TestDecodeSeparatePlanes: a stream of separate color planes decodes to
// what ffmpeg gives for each plane coded as a monochrome stream (see
// testdata/MANIFEST): ffmpeg does not decode separate planes itself. The
// MD5 is of every frame's Y, Cb and Cr in turn.
func TestDecodeSeparatePlanes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "inter-separate.264"))
	if err != nil {
		t.Fatal(err)
	}
	h, n := md5.New(), 0
	err = Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
		if f.Inter != nil {
			return f.Inter
		}
		writeFrame(h, f)
		n++
		return nil
	})
	if err != nil {
		t.Fatalf("after %d frames: %v", n, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); n != 12 || got != "17a4b783b24bec1792344d13b63be4f5" {
		t.Fatalf("%d frames, MD5 %s", n, got)
	}
}
