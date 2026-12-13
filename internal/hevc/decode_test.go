package hevc

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/video"
)

// decodeRaw decodes a stream and gives each frame in output order as
// rawFrame writes it, and how many of them are P or B frames. Every frame
// must decode.
func decodeRaw(t *testing.T, data []byte) (frames [][]byte, inter int) {
	t.Helper()
	err := Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
		if f.Index != len(frames) {
			t.Fatalf("frame %d came out as frame %d", len(frames), f.Index)
		}
		if f.Inter != nil {
			t.Fatalf("frame %d is not decoded: %v", f.Index, f.Inter)
		}
		if f.Type != 'I' {
			inter++
		}
		frames = append(frames, rawFrame(f))
		return nil
	})
	if err != nil {
		t.Fatalf("after %d frames: %v", len(frames), err)
	}
	return frames, inter
}

// TestDecodeTestdata: every frame of the H.265 test streams, the intra ones
// and the four predicted from them, in each container, decodes to what
// ffmpeg decodes; and so does every frame of hevc-inter.265, whose B
// pictures use weighted prediction, and of hevc-444.265, 4:4:4 at 10 bits.
func TestDecodeTestdata(t *testing.T) {
	for _, name := range []string{"hevc.265", "hevc.ts", "hevc.mp4"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "testdata", "video", name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, inter := decodeRaw(t, data)
			if len(got) != 6 || inter != 4 {
				t.Fatalf("%d frames, %d inter", len(got), inter)
			}
			compareFFmpegFile(t, path, got, "")
		})
	}
	t.Run("hevc-inter.265", func(t *testing.T) {
		path := filepath.Join("..", "..", "testdata", "video", "hevc-inter.265")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, inter := decodeRaw(t, data)
		if len(got) != 8 || inter != 7 || !codesWeights(t, data) {
			t.Fatalf("%d frames, %d inter, weighted %v", len(got), inter, codesWeights(t, data))
		}
		compareFFmpegFile(t, path, got, "")
	})
	t.Run("hevc-444.265", func(t *testing.T) {
		path := filepath.Join("..", "..", "testdata", "video", "hevc-444.265")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, inter := decodeRaw(t, data)
		if len(got) != 8 || inter != 7 {
			t.Fatalf("%d frames, %d inter", len(got), inter)
		}
		compareFFmpegFile(t, path, got, "")
	})
}

// TestDecodeSAOPinned: every frame of the streams ffmpeg 9.0.1 decodes
// wrongly, SAO at CTB corners with asymmetric partitions or lossless coding
// units, is VideoToolbox's: the MD5 of all the frames as ffmpeg writes raw
// video.
func TestDecodeSAOPinned(t *testing.T) {
	for _, c := range []struct {
		name, sum     string
		frames, inter int
	}{
		{"hevc-sao-amp.265", "c9db18399470a2b4a6cc65aecb7fdcd1", 12, 11},
		{"hevc-sao-lossless.265", "2aaaa9a1876cb2658354d84bab8d056c", 16, 15},
	} {
		t.Run(c.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", c.name))
			if err != nil {
				t.Fatal(err)
			}
			got, inter := decodeRaw(t, data)
			if len(got) != c.frames || inter != c.inter {
				t.Fatalf("%d frames, %d inter", len(got), inter)
			}
			h := md5.New()
			for _, f := range got {
				h.Write(f)
			}
			if sum := hex.EncodeToString(h.Sum(nil)); sum != c.sum {
				t.Errorf("MD5 %s, VideoToolbox's is %s", sum, c.sum)
			}
		})
	}
}

// x265LavfiStream makes a stream with libx265 of frames frames of the
// lavfi source src in pixFmt, with the x265 parameters params. It skips
// the test when ffmpeg cannot.
func x265LavfiStream(t *testing.T, src, pixFmt, params string, frames int) string {
	t.Helper()
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	path := filepath.Join(t.TempDir(), "x265.hevc")
	cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi",
		"-i", src, "-frames:v", strconv.Itoa(frames), "-pix_fmt", pixFmt,
		"-c:v", "libx265", "-x265-params", "log-level=error:"+params, "-f", "hevc", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg does not make it: %v: %s", err, out)
	}
	return path
}

// x265Cases are the streams TestDecodeX265 makes: the intra coded ones
// (keyint 1), in the forms the test streams do not cover, then the inter
// coded ones, in the forms inter prediction takes. Each name says what it
// covers. The parameters avoid what ffmpeg 9.0 itself decodes wrongly: with
// SAO, a small CTB and AMP or lossless coding units, its SAO reads a
// sample at a CTB corner before the deblocking filter has written it,
// where VideoToolbox and this package agree. Those codings, with SAO, are
// TestDecodeSAOPinned's, pinned to VideoToolbox's output.
var x265Cases = []struct {
	name, src, size, pixFmt, params string
	frames, inter                   int // the frames, and the least of them P or B
}{
	{"intra 8-bit", "testsrc2", "176x144", "yuv420p", "keyint=1", 4, 0},
	{"intra 10-bit", "testsrc2", "176x144", "yuv420p10le", "keyint=1", 4, 0},
	{"intra monochrome", "testsrc2", "96x64", "gray", "keyint=1", 4, 0},
	{"intra odd size", "testsrc2", "130x70", "yuv420p", "keyint=1", 4, 0},
	{"intra slices", "testsrc2", "352x288", "yuv420p", "keyint=1:slices=4", 4, 0},
	{"intra wpp", "testsrc2", "352x288", "yuv420p", "keyint=1:wpp=1", 4, 0},
	{"intra no wpp, small CTUs", "testsrc2", "200x120", "yuv420p", "keyint=1:wpp=0:ctu=16:min-cu-size=8", 4, 0},
	{"intra sign hiding off, rdoq", "testsrc2", "176x144", "yuv420p", "keyint=1:signhide=0:rdoq-level=2", 4, 0},
	{"intra lossless", "testsrc2", "64x48", "yuv420p", "keyint=1:lossless=1", 4, 0},
	{"intra no deblocking, no SAO", "testsrc2", "176x144", "yuv420p", "keyint=1:no-deblock=1:no-sao=1", 4, 0},
	{"P frames", "testsrc2", "176x144", "yuv420p", "bframes=0:ref=1", 12, 11},
	{"B frames", "testsrc2", "176x144", "yuv420p", "bframes=3:b-pyramid=0:ref=2", 12, 11},
	{"hierarchical GOP", "testsrc2", "176x144", "yuv420p", "keyint=16:bframes=7:b-pyramid=1:ref=4", 24, 22},
	{"several references", "testsrc2", "176x144", "yuv420p", "bframes=4:ref=6", 16, 15},
	{"weighted prediction", "testsrc2=size=176x144:rate=25,fade=in:0:12,null", "", "yuv420p",
		"weightp=1:weightb=1:bframes=3", 16, 12},
	{"10-bit", "testsrc2", "176x144", "yuv420p10le", "bframes=3:ref=3", 12, 11},
	{"10-bit weighted", "testsrc2=size=176x144:rate=25,fade=out:4:12,null", "", "yuv420p10le",
		"weightp=1:weightb=1:bframes=3", 16, 12},
	{"monochrome", "testsrc2", "96x64", "gray", "bframes=3", 12, 11},
	{"odd size", "testsrc2", "130x70", "yuv420p", "bframes=3", 12, 11},
	{"slices", "testsrc2", "352x288", "yuv420p", "bframes=3:slices=4", 8, 7},
	{"wpp", "testsrc2", "352x288", "yuv420p", "bframes=3:wpp=1", 8, 7},
	{"open GOP", "testsrc2", "176x144", "yuv420p", "keyint=8:min-keyint=8:bframes=3:open-gop=1", 24, 21},
	{"AMP, rectangles, small CTUs", "testsrc2", "200x120", "yuv420p",
		"bframes=3:ctu=16:min-cu-size=8:amp=1:rect=1:max-merge=5:no-sao=1", 24, 23},
	{"lossless", "testsrc2", "64x48", "yuv420p", "bframes=3:lossless=1", 8, 7},
	{"lossless coding units", "testsrc2", "176x144", "yuv420p", "bframes=3:cu-lossless=1:psy-rd=0:no-sao=1", 8, 7},
	{"scaling lists", "testsrc2", "176x144", "yuv420p", "bframes=3:scaling-list=default", 12, 11},
	{"constrained intra", "testsrc2", "176x144", "yuv420p", "bframes=3:constrained-intra=1", 12, 11},
	{"transform skip, no TMVP", "testsrc2", "176x144", "yuv420p",
		"bframes=3:tskip=1:signhide=0:rdoq-level=2:no-tmvp=1", 12, 11},
	{"4:2:2", "testsrc2", "176x144", "yuv422p", "bframes=3:ref=3", 12, 11},
	{"4:2:2 10-bit", "testsrc2", "130x70", "yuv422p10le", "bframes=3:amp=1:rect=1", 12, 11},
	{"4:4:4", "testsrc2", "176x144", "yuv444p", "bframes=3:ref=3", 12, 11},
	{"4:4:4 12-bit", "testsrc2", "130x70", "yuv444p12le", "bframes=3:weightp=1", 12, 11},
	{"4:2:0 12-bit", "testsrc2", "176x144", "yuv420p12le", "bframes=3", 12, 11},
	{"monochrome 12-bit", "testsrc2", "96x64", "gray12le", "bframes=3", 12, 11},
	{"ref 10-bit wpp slices", "testsrc2", "352x288", "yuv420p10le", "bframes=4:ref=4:wpp=1:slices=2:amp=1:rect=1", 12, 11},
}

// TestDecodeX265: every frame of streams libx265 writes, intra and inter,
// decodes to what ffmpeg decodes, sample for sample.
func TestDecodeX265(t *testing.T) {
	for _, c := range x265Cases {
		t.Run(c.name, func(t *testing.T) {
			src := c.src
			if c.size != "" {
				src += "=size=" + c.size + ":rate=25"
			}
			path := x265LavfiStream(t, src, c.pixFmt, c.params, c.frames)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, inter := decodeRaw(t, data)
			if len(got) != c.frames || inter < c.inter {
				t.Fatalf("%d frames, %d P or B; %d and at least %d expected", len(got), inter, c.frames, c.inter)
			}
			if strings.Contains(c.params, "weightp=1") && !codesWeights(t, data) {
				t.Fatalf("no slice codes pred_weight_table()")
			}
			compareFFmpegFile(t, path, got, "")
		})
	}
}

// TestDecodeDeepIntermediates decodes inter streams of x265Cases with the
// int32 intermediates that bit depths above 12 take, to ffmpeg's output.
// The Monochrome 16, High Throughput 4:4:4 14 and Screen-Extended High
// Throughput 4:4:4 14 profiles of Annex A allow P and B slices deeper
// than 12 bits, but no encoder at hand writes them and no conformance
// stream has them, so this checks that path's arithmetic where it must
// agree with the int16 one.
func TestDecodeDeepIntermediates(t *testing.T) {
	deepFrom = 0
	t.Cleanup(func() { deepFrom = 13 })
	for _, c := range x265Cases {
		switch c.name {
		case "B frames", "weighted prediction", "10-bit weighted", "4:4:4 12-bit", "monochrome 12-bit", "4:2:2 10-bit":
		default:
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			src := c.src
			if c.size != "" {
				src += "=size=" + c.size + ":rate=25"
			}
			path := x265LavfiStream(t, src, c.pixFmt, c.params, c.frames)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, inter := decodeRaw(t, data)
			if len(got) != c.frames || inter < c.inter {
				t.Fatalf("%d frames, %d P or B", len(got), inter)
			}
			compareFFmpegFile(t, path, got, "")
		})
	}
}

// codesWeights tells whether a slice of the stream data codes
// pred_weight_table().
func codesWeights(t *testing.T, data []byte) bool {
	t.Helper()
	var spss [video.HEVCMaxSPS]*video.HEVCSPS
	var ppss [video.HEVCMaxPPS]*video.HEVCPPS
	found := false
	if _, err := video.EachUnit(bytes.NewReader(data), int64(len(data)), func(u []byte) error {
		typ := int(u[0] >> 1 & 0x3F)
		rbsp := video.Unescape(u[2:])
		switch {
		case typ == video.HEVCNALSPS:
			if sps, err := video.ParseHEVCSPS(rbsp); err == nil {
				spss[sps.ID] = sps
			}
		case typ == video.HEVCNALPPS:
			if pps, err := video.ParseHEVCPPS(rbsp); err == nil {
				ppss[pps.ID] = pps
			}
		case typ <= video.HEVCNALIRAPMax:
			h, err := video.ParseHEVCSlice(rbsp, typ, int(u[1]&7)-1, &spss, &ppss)
			if err != nil {
				return err
			}
			found = found || h.Weights != nil
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return found
}

// TestDecodeX265FromCRA: a stream that starts at a CRA picture with RASL
// pictures after it, cut out of an open GOP stream: the RASL pictures,
// which refer to pictures before the CRA, are neither decoded nor output
// (8.1.3), and the rest decode as ffmpeg decodes them.
func TestDecodeX265FromCRA(t *testing.T) {
	path := x265LavfiStream(t, "testsrc2=size=176x144:rate=25", "yuv420p",
		"keyint=8:min-keyint=8:bframes=3:open-gop=1", 24)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The parameter sets, then everything from the second CRA picture on.
	var cut []byte
	cras := 0
	if _, err := video.EachUnit(bytes.NewReader(data), int64(len(data)), func(u []byte) error {
		typ := int(u[0] >> 1 & 0x3F)
		if typ == 21 { // CRA_NUT
			cras++
		}
		if cras >= 2 || typ >= video.HEVCNALVPS && typ <= video.HEVCNALPPS {
			cut = append(append(cut, 0, 0, 0, 1), u...)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if cras < 2 {
		t.Fatalf("%d CRA pictures", cras)
	}
	cutPath := filepath.Join(t.TempDir(), "cra.hevc")
	if err := os.WriteFile(cutPath, cut, 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := decodeRaw(t, cut)
	if len(got) == 0 || len(got) > 16-3 {
		t.Fatalf("%d frames from the CRA picture on; its 3 RASL pictures are not output", len(got))
	}
	compareFFmpegFile(t, cutPath, got, "")
}

// TestDecodeRefused: a stream bigger than the bound is refused before
// anything is allocated, as ErrUnsupported.
func TestDecodeRefused(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "hevc.265"))
	if err != nil {
		t.Fatal(err)
	}
	err = decode(context.Background(), bytes.NewReader(data), int64(len(data)), options{maxSamples: 64 * 47},
		func(*Frame) error { return nil })
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("too big: %v", err)
	}
}
