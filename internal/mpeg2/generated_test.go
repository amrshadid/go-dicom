package mpeg2

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// generatedStreams are encoder settings that reach the coding tools one by
// one: ffmpeg's MPEG-2 and MPEG-1 encoders make each stream from its test
// pattern, and every frame is compared with ffmpeg's decoding of it.
var generatedStreams = []struct {
	name string
	args []string
}{
	{"progressive", []string{"-c:v", "mpeg2video", "-g", "12", "-bf", "2"}},
	{"interlaced", []string{"-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-vf", "setfield=tff", "-g", "9", "-bf", "2"}},
	{"bottom first", []string{"-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-vf", "setfield=bff", "-bf", "1"}},
	{"alternate scan", []string{"-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-alternate_scan", "1", "-bf", "2"}},
	{"intra vlc", []string{"-c:v", "mpeg2video", "-intra_vlc", "1", "-bf", "2"}},
	{"non-linear quantiser", []string{"-c:v", "mpeg2video", "-non_linear_quant", "1", "-qscale:v", "20", "-qmax", "28", "-bf", "2"}},
	{"dc precision 10", []string{"-c:v", "mpeg2video", "-dc", "10", "-bf", "2"}},
	{"low quality", []string{"-c:v", "mpeg2video", "-qscale:v", "31", "-bf", "3"}},
	{"high quality", []string{"-c:v", "mpeg2video", "-qscale:v", "1", "-bf", "2"}},
	{"matrices", []string{"-c:v", "mpeg2video", "-bf", "2",
		"-intra_matrix", "8,16,19,22,26,27,29,34,16,16,22,24,27,29,34,37,19,22,26,27,29,34,34,38,22,22,26,27,29,34,37,40,22,26,27,29,32,35,40,48,26,27,29,32,35,40,48,58,26,27,29,34,38,46,56,69,27,29,35,38,46,56,69,83",
		"-inter_matrix", "16,20,24,28,32,36,40,44,20,24,28,32,36,40,44,48,24,28,32,36,40,44,48,52,28,32,36,40,44,48,52,56,32,36,40,44,48,52,56,60,36,40,44,48,52,56,60,64,40,44,48,52,56,60,64,68,44,48,52,56,60,64,68,72"}},
	{"4:2:2", []string{"-c:v", "mpeg2video", "-pix_fmt", "yuv422p", "-flags", "+ilme+ildct", "-bf", "2"}},
	{"closed gop", []string{"-c:v", "mpeg2video", "-flags", "+cgop", "-sc_threshold", "1000000000", "-g", "6", "-bf", "2"}},
	{"mpeg-1", []string{"-c:v", "mpeg1video", "-bf", "2"}},
	{"mpeg-1 low quality", []string{"-c:v", "mpeg1video", "-qscale:v", "31", "-bf", "2"}},
}

// generatedSizes are the frame sizes the streams are made at: odd
// macroblocks, Main Level's 720x576, and High Level's 1920x1080, which is
// not a whole number of macroblocks high.
var generatedSizes = []string{"176x120", "720x576", "1920x1080"}

// TestGeneratedStreams: every frame of every generated stream decodes to
// what ffmpeg decodes, sample for sample.
func TestGeneratedStreams(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	dir := t.TempDir()
	streams, frames := 0, 0
	for _, size := range generatedSizes {
		for _, c := range generatedStreams {
			if testing.Short() && size == "1920x1080" {
				continue
			}
			t.Run(size+"/"+c.name, func(t *testing.T) {
				path := filepath.Join(dir, "s.mpg")
				n := "13"
				if size == "1920x1080" {
					n = "7"
				}
				args := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=" + size + ":rate=25",
					"-frames:v", n}, c.args...)
				format := "mpeg2video"
				if c.args[1] == "mpeg1video" {
					format = "mpeg1video"
				}
				args = append(args, "-f", format, path)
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
				got, missing := decodeMD5s(t, data)
				if missing != 0 {
					t.Fatalf("%d frames missing", missing)
				}
				compareMD5s(t, got, ffmpegMD5s(t, path))
				if !t.Failed() {
					streams++
					frames += len(got)
				}
			})
		}
	}
	t.Logf("sample for sample as ffmpeg decodes them: %d generated streams, %d frames", streams, frames)
}
