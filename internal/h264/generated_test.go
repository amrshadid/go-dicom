package h264

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// generatedStreams are libx264 settings that reach the coding tools one by
// one. Every stream is made of intra frames (keyint 1) unless it says
// otherwise, and every frame must decode to what ffmpeg decodes.
var generatedStreams = []struct {
	name   string
	params string // -x264-params
	args   []string
}{
	{"cabac 8x8", "keyint=1", nil},
	{"cavlc 8x8", "keyint=1:cabac=0", nil},
	{"cabac 4x4", "keyint=1:8x8dct=0", nil},
	{"cavlc 4x4", "keyint=1:cabac=0:8x8dct=0", nil},
	{"baseline", "keyint=1", []string{"-profile:v", "baseline"}},
	{"main", "keyint=1", []string{"-profile:v", "main"}},
	{"slices", "keyint=1:slices=5", nil},
	{"cavlc slices", "keyint=1:slices=3:cabac=0", nil},
	{"no deblocking", "keyint=1:no-deblock=1", nil},
	{"deblock offsets", "keyint=1:deblock=-3,4", nil},
	{"strong deblocking", "keyint=1:deblock=6,6", nil},
	{"chroma qp offset", "keyint=1:chroma-qp-offset=-7", nil},
	{"qp 1", "keyint=1:qp=1", nil},
	{"qp 51", "keyint=1:qp=51", nil},
	{"qp 51 cavlc", "keyint=1:qp=51:cabac=0", nil},
	{"jvt matrices", "keyint=1:cqm=jvt", nil},
	{"custom matrices", "keyint=1:cqm4iy=6,12,19,26,12,19,26,30,19,26,30,35,26,30,35,40:cqm4ic=10,14,20,24,14,20,24,27,20,24,27,30,24,27,30,34:" +
		"cqm8i=6,10,13,16,18,23,25,27,10,11,16,18,23,25,27,29,13,16,18,23,25,27,29,31,16,18,23,25,27,29,31,33,18,23,25,27,29,31,33,36,23,25,27,29,31,33,36,38,25,27,29,31,33,36,38,40,27,29,31,33,36,38,40,42", nil},
	{"mbaff tff", "keyint=1:interlaced=1:tff=1", nil},
	{"mbaff bff", "keyint=1:interlaced=1:bff=1", nil},
	{"mbaff cavlc", "keyint=1:interlaced=1:cabac=0", nil},
	{"mbaff 4x4", "keyint=1:interlaced=1:8x8dct=0", nil},
	{"mbaff slices", "keyint=1:interlaced=1:slices=3", nil},
	{"gray", "keyint=1", []string{"-pix_fmt", "gray"}},
	{"gray cavlc", "keyint=1:cabac=0", []string{"-pix_fmt", "gray"}},
	{"inter frames", "keyint=5:bframes=2:b-pyramid=normal", nil},
	{"inter frames mbaff", "keyint=4:bframes=3:interlaced=1", nil},
	{"open gop", "keyint=6:bframes=2:open-gop=1", nil},
	{"p frames", "keyint=30:bframes=0:ref=1", nil},
	{"p frames cavlc", "keyint=30:bframes=0:cabac=0", nil},
	{"baseline inter", "keyint=30", []string{"-profile:v", "baseline"}},
	{"b pyramid", "keyint=30:bframes=3:b-pyramid=normal:ref=4", nil},
	{"b pyramid cavlc", "keyint=30:bframes=3:b-pyramid=normal:ref=4:cabac=0", nil},
	{"b strict pyramid", "keyint=30:bframes=5:b-pyramid=strict", nil},
	{"many refs", "keyint=30:bframes=2:ref=16:mixed-refs=1", nil},
	{"spatial direct", "keyint=30:bframes=3:direct=spatial", nil},
	{"temporal direct", "keyint=30:bframes=3:direct=temporal", nil},
	{"temporal direct cavlc", "keyint=30:bframes=3:direct=temporal:cabac=0", nil},
	{"all partitions", "keyint=30:bframes=3:partitions=all:8x8dct=0", nil},
	{"all partitions 8x8", "keyint=30:bframes=3:partitions=all", nil},
	{"weighted p", "keyint=30:bframes=0:weightp=2:ref=3", nil},
	{"weighted p cavlc", "keyint=30:bframes=0:weightp=2:cabac=0", nil},
	{"implicit b", "keyint=30:bframes=3:weightb=1", nil},
	{"inter slices", "keyint=30:bframes=2:slices=4", nil},
	{"inter slices cavlc", "keyint=30:bframes=2:slices=3:cabac=0", nil},
	{"inter no deblocking", "keyint=30:bframes=2:no-deblock=1", nil},
	{"inter deblock offsets", "keyint=30:bframes=2:deblock=-2,3", nil},
	{"inter qp 51", "keyint=30:bframes=2:qp=51", nil},
	{"inter qp 10", "keyint=30:bframes=2:qp=10", nil},
	{"inter matrices", "keyint=30:bframes=2:cqm=jvt", nil},
	{"constrained intra", "keyint=30:bframes=0:constrained-intra=1", []string{"-profile:v", "baseline"}},
	{"intra refresh", "keyint=30:bframes=0:intra-refresh=1", nil},
	{"wide motion", "keyint=30:bframes=2:me=umh:merange=64:subme=9", nil},
	{"inter gray", "keyint=30:bframes=2", []string{"-pix_fmt", "gray"}},
	{"mbaff b pyramid", "keyint=30:bframes=3:b-pyramid=normal:ref=4:interlaced=1", nil},
	{"mbaff bff inter", "keyint=30:bframes=2:interlaced=1:bff=1", nil},
	{"mbaff cavlc inter", "keyint=30:bframes=2:interlaced=1:cabac=0", nil},
	{"mbaff spatial direct", "keyint=30:bframes=3:direct=spatial:interlaced=1", nil},
	{"mbaff temporal direct", "keyint=30:bframes=3:direct=temporal:interlaced=1", nil},
	{"mbaff temporal cavlc", "keyint=30:bframes=3:direct=temporal:interlaced=1:cabac=0", nil},
	{"mbaff weighted p", "keyint=30:bframes=0:weightp=2:ref=3:interlaced=1", nil},
	{"mbaff implicit b", "keyint=30:bframes=3:weightb=1:interlaced=1", nil},
	{"mbaff inter slices", "keyint=30:bframes=2:slices=3:interlaced=1", nil},
	{"mbaff constrained intra", "keyint=30:bframes=0:constrained-intra=1:interlaced=1", nil},
	{"mbaff 4x4 inter", "keyint=30:bframes=2:partitions=all:8x8dct=0:interlaced=1", nil},
	// High 10: x264's qp counts from -QpBdOffsetY, so qp=1 is a SliceQPY
	// of -11 (qp=0 would be lossless).
	{"high10", "keyint=1", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 cavlc 4x4", "keyint=1:cabac=0:8x8dct=0", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 qp 1", "keyint=1:qp=1", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 qp 1 cavlc", "keyint=1:qp=1:cabac=0", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 qp 63", "keyint=30:bframes=2:qp=63", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 chroma qp offset", "keyint=1:qp=4:chroma-qp-offset=-12", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 matrices", "keyint=1:cqm=jvt", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 mbaff", "keyint=1:interlaced=1", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 gray", "keyint=30:bframes=2", []string{"-pix_fmt", "gray10le"}},
	{"high10 inter", "keyint=30:bframes=3:b-pyramid=normal:ref=4", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 inter cavlc", "keyint=30:bframes=3:b-pyramid=normal:cabac=0", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 inter low qp", "keyint=30:bframes=2:qp=2:aq-mode=2", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 weighted p", "keyint=30:bframes=0:weightp=2:ref=3", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 implicit b", "keyint=30:bframes=3:weightb=1", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 temporal direct", "keyint=30:bframes=3:direct=temporal", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 mbaff inter", "keyint=30:bframes=3:interlaced=1", []string{"-pix_fmt", "yuv420p10le"}},
	{"high10 mbaff inter cavlc", "keyint=30:bframes=2:interlaced=1:cabac=0", []string{"-pix_fmt", "yuv420p10le"}},
	// High 4:2:2, 8 and 10 bits.
	{"422", "keyint=1", []string{"-pix_fmt", "yuv422p"}},
	{"422 cavlc 4x4", "keyint=1:cabac=0:8x8dct=0", []string{"-pix_fmt", "yuv422p"}},
	{"422 chroma qp offset", "keyint=1:chroma-qp-offset=-9", []string{"-pix_fmt", "yuv422p"}},
	{"422 qp 51", "keyint=1:qp=51", []string{"-pix_fmt", "yuv422p"}},
	{"422 qp 51 cavlc", "keyint=1:qp=51:cabac=0", []string{"-pix_fmt", "yuv422p"}},
	{"422 matrices", "keyint=1:cqm=jvt", []string{"-pix_fmt", "yuv422p"}},
	{"422 mbaff", "keyint=1:interlaced=1", []string{"-pix_fmt", "yuv422p"}},
	{"422 mbaff cavlc", "keyint=1:interlaced=1:cabac=0", []string{"-pix_fmt", "yuv422p"}},
	{"422 inter", "keyint=30:bframes=3:b-pyramid=normal:ref=4", []string{"-pix_fmt", "yuv422p"}},
	{"422 inter cavlc", "keyint=30:bframes=3:b-pyramid=normal:cabac=0", []string{"-pix_fmt", "yuv422p"}},
	{"422 inter 4x4", "keyint=30:bframes=2:partitions=all:8x8dct=0", []string{"-pix_fmt", "yuv422p"}},
	{"422 weighted p", "keyint=30:bframes=0:weightp=2:ref=3", []string{"-pix_fmt", "yuv422p"}},
	{"422 implicit b", "keyint=30:bframes=3:weightb=1", []string{"-pix_fmt", "yuv422p"}},
	{"422 temporal direct", "keyint=30:bframes=3:direct=temporal", []string{"-pix_fmt", "yuv422p"}},
	{"422 wide motion", "keyint=30:bframes=2:me=umh:merange=64:subme=9", []string{"-pix_fmt", "yuv422p"}},
	{"422 mbaff inter", "keyint=30:bframes=3:interlaced=1", []string{"-pix_fmt", "yuv422p"}},
	{"422 mbaff inter cavlc", "keyint=30:bframes=2:interlaced=1:cabac=0", []string{"-pix_fmt", "yuv422p"}},
	{"422 mbaff weighted p", "keyint=30:bframes=0:weightp=2:ref=3:interlaced=1", []string{"-pix_fmt", "yuv422p"}},
	{"422 mbaff constrained intra", "keyint=30:bframes=0:constrained-intra=1:interlaced=1", []string{"-pix_fmt", "yuv422p"}},
	{"422 10-bit", "keyint=1", []string{"-pix_fmt", "yuv422p10le"}},
	{"422 10-bit qp 1 cavlc", "keyint=1:qp=1:cabac=0", []string{"-pix_fmt", "yuv422p10le"}},
	{"422 10-bit inter", "keyint=30:bframes=3:b-pyramid=normal:ref=4", []string{"-pix_fmt", "yuv422p10le"}},
	{"422 10-bit inter low qp", "keyint=30:bframes=2:qp=2", []string{"-pix_fmt", "yuv422p10le"}},
	{"422 10-bit mbaff inter", "keyint=30:bframes=3:interlaced=1:weightb=1", []string{"-pix_fmt", "yuv422p10le"}},
	{"422 10-bit weighted p cavlc", "keyint=30:bframes=0:weightp=2:cabac=0", []string{"-pix_fmt", "yuv422p10le"}},
	// High 4:4:4 Predictive, 8 and 10 bits, YCbCr and RGB.
	{"444", "keyint=1", []string{"-pix_fmt", "yuv444p"}},
	{"444 cavlc 4x4", "keyint=1:cabac=0:8x8dct=0", []string{"-pix_fmt", "yuv444p"}},
	{"444 cavlc 8x8", "keyint=1:cabac=0", []string{"-pix_fmt", "yuv444p"}},
	{"444 chroma qp offset", "keyint=1:chroma-qp-offset=-9", []string{"-pix_fmt", "yuv444p"}},
	{"444 qp 51", "keyint=1:qp=51", []string{"-pix_fmt", "yuv444p"}},
	{"444 matrices", "keyint=1:cqm=jvt", []string{"-pix_fmt", "yuv444p"}},
	{"444 mbaff", "keyint=1:interlaced=1", []string{"-pix_fmt", "yuv444p"}},
	{"444 inter", "keyint=30:bframes=3:b-pyramid=normal:ref=4", []string{"-pix_fmt", "yuv444p"}},
	{"444 inter cavlc", "keyint=30:bframes=2:cabac=0", []string{"-pix_fmt", "yuv444p"}},
	{"444 inter 4x4", "keyint=30:bframes=2:partitions=all:8x8dct=0", []string{"-pix_fmt", "yuv444p"}},
	{"444 weighted p", "keyint=30:bframes=0:weightp=2:ref=3", []string{"-pix_fmt", "yuv444p"}},
	{"444 implicit b", "keyint=30:bframes=3:weightb=1", []string{"-pix_fmt", "yuv444p"}},
	{"444 temporal direct", "keyint=30:bframes=3:direct=temporal", []string{"-pix_fmt", "yuv444p"}},
	{"444 inter matrices", "keyint=30:bframes=2:cqm=jvt", []string{"-pix_fmt", "yuv444p"}},
	{"444 mbaff inter", "keyint=30:bframes=3:interlaced=1", []string{"-pix_fmt", "yuv444p"}},
	{"444 mbaff inter cavlc", "keyint=30:bframes=2:interlaced=1:cabac=0", []string{"-pix_fmt", "yuv444p"}},
	{"444 mbaff constrained intra", "keyint=30:bframes=0:constrained-intra=1:interlaced=1", []string{"-pix_fmt", "yuv444p"}},
	{"444 rgb", "keyint=30:bframes=2", []string{"-pix_fmt", "gbrp"}},
	{"444 10-bit", "keyint=1", []string{"-pix_fmt", "yuv444p10le"}},
	{"444 10-bit qp 1 cavlc", "keyint=1:qp=1:cabac=0", []string{"-pix_fmt", "yuv444p10le"}},
	{"444 10-bit inter", "keyint=30:bframes=3:b-pyramid=normal:ref=4", []string{"-pix_fmt", "yuv444p10le"}},
	{"444 10-bit mbaff inter", "keyint=30:bframes=2:interlaced=1:weightp=2", []string{"-pix_fmt", "yuv444p10le"}},
	// Lossless: x264's qp 0 is qpprime_y_zero_transform_bypass_flag with
	// QP'Y 0, in High 4:4:4 Predictive whatever the chroma format.
	{"lossless 444", "keyint=1:qp=0", []string{"-pix_fmt", "yuv444p"}},
	{"lossless 444 cavlc", "keyint=1:qp=0:cabac=0", []string{"-pix_fmt", "yuv444p"}},
	{"lossless 444 inter", "keyint=30:bframes=2:qp=0", []string{"-pix_fmt", "yuv444p"}},
	{"lossless 444 mbaff", "keyint=30:bframes=2:qp=0:interlaced=1", []string{"-pix_fmt", "yuv444p"}},
	{"lossless 444 10-bit", "keyint=30:bframes=2:qp=0", []string{"-pix_fmt", "yuv444p10le"}},
	{"lossless 420", "keyint=30:bframes=2:qp=0", []string{"-pix_fmt", "yuv420p10le"}},
	{"lossless 420 cavlc", "keyint=1:qp=0:cabac=0", []string{"-pix_fmt", "yuv420p10le"}},
	{"lossless 422", "keyint=30:bframes=2:qp=0", []string{"-pix_fmt", "yuv422p10le"}},
	{"lossless 422 mbaff", "keyint=1:qp=0:interlaced=1", []string{"-pix_fmt", "yuv422p10le"}},
	{"lossless gray", "keyint=30:bframes=2:qp=0", []string{"-pix_fmt", "gray"}},
}

// generatedSizes are the frame sizes the streams are made at: one
// macroblock, odd macroblocks with cropping, and 1920x1080, which is not
// a whole number of macroblocks high.
var generatedSizes = []string{"16x16", "98x76", "352x288", "1920x1080"}

// TestGeneratedStreams: every frame of every generated stream decodes to
// what ffmpeg decodes, sample for sample.
func TestGeneratedStreams(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	dir := t.TempDir()
	streams, frames := 0, 0
	for _, size := range generatedSizes {
		for _, c := range generatedStreams {
			// 1080p streams take minutes under the race detector, which
			// they add nothing to: the run without it decodes them.
			if (testing.Short() || raceEnabled) && size == "1920x1080" {
				continue
			}
			t.Run(size+"/"+c.name, func(t *testing.T) {
				path := filepath.Join(dir, "s.264")
				n := "10"
				if strings.Contains(c.params, "keyint=30") {
					n = "24"
				}
				if size == "1920x1080" {
					n = "4"
				}
				args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=" + size + ":rate=25",
					"-frames:v", n, "-c:v", "libx264", "-x264-params", c.params}
				args = append(args, c.args...)
				args = append(args, "-f", "h264", path)
				cmd := exec.Command(ffmpeg, args...)
				var errs bytes.Buffer
				cmd.Stderr = &errs
				if err := cmd.Run(); err != nil {
					t.Fatalf("ffmpeg: %v: %s", err, errs.String())
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				got := decodeMD5s(t, data)
				compared := compareMD5s(t, got, ffmpegMD5s(t, path))
				if compared == 0 {
					t.Fatal("no frame decoded")
				}
				if compared != len(got) {
					t.Errorf("%d of %d frames decoded", compared, len(got))
				}
				if !t.Failed() {
					streams++
					frames += compared
				}
			})
		}
	}
	t.Logf("sample for sample as ffmpeg decodes them: %d generated streams, %d frames", streams, frames)
}
