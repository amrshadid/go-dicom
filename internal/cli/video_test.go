package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/testvideo"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
	"github.com/amrshadid/go-dicom/video"
)

// videoFile writes a Video Endoscopic instance of a test stream.
func videoFile(t *testing.T, name, syntax string) string {
	t.Helper()
	ds := testvideo.Instance(t, "1.2.3.71", syntax, testvideo.Stream(t, name), 3)
	path := filepath.Join(t.TempDir(), "video.dcm")
	if err := os.WriteFile(path, testvideo.File(t, ds), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func probeFile(t *testing.T, path string) *video.Info {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := video.Probe(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return info
}

// TestConvertVideo: convert writes the stream as MP4, as the Annex B
// stream, or as stored, the format from -format or the output's name.
func TestConvertVideo(t *testing.T) {
	for _, c := range []struct {
		stream, syntax, out string
		args                []string
		container           video.Container
	}{
		{"avc.ts", testvideo.MPEG4HP41, "out.mp4", nil, video.MP4},
		{"avc.ts", testvideo.MPEG4HP41, "out.264", nil, video.ES},
		{"hevc.mp4", testvideo.HEVCMP51, "out.bin", []string{"--format", "h265"}, video.ES},
		{"hevc.ts", testvideo.HEVCMP51, "out.mp4", nil, video.MP4},
		{"mpeg2.ts", testvideo.MPEG2MPML, "out.mpg", nil, video.TS},
	} {
		in := videoFile(t, c.stream, c.syntax)
		out := filepath.Join(t.TempDir(), c.out)
		if err := NewConvertCommand().Execute(append([]string{in, out}, c.args...)); err != nil {
			t.Fatalf("%s to %s: %v", c.stream, c.out, err)
		}
		info := probeFile(t, out)
		if info.Container != c.container || info.Frames != 6 || len(info.Warnings) != 0 {
			t.Errorf("%s to %s: %v %q", c.stream, c.out, info, info.Warnings)
		}
	}
	in := videoFile(t, "mpeg2.ts", testvideo.MPEG2MPML)
	for _, out := range []string{"out.mp4", "out.265"} {
		target := filepath.Join(t.TempDir(), out)
		if err := NewConvertCommand().Execute([]string{in, target}); err == nil {
			t.Errorf("MPEG-2 to %s: no error", out)
		}
		if _, err := os.Stat(target); err == nil {
			t.Errorf("MPEG-2 to %s: a file was left", out)
		}
	}
}

// TestShowVideo: show prints what the stream holds under the table, and
// show --json has it as "video".
func TestShowVideo(t *testing.T) {
	path := videoFile(t, "avc.ts", testvideo.MPEG4HP41)
	var out bytes.Buffer
	if err := (&ShowCommand{out: &out}).Execute([]string{path}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Video stream:", "H.264 Main", "64x48", "25 fps", "6 (6 pictures)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("show has no %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := (&ShowCommand{out: &out}).Execute([]string{path, "--json"}); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Video *showVideo `json:"video"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if v := doc.Video; v == nil || v.Codec != "H.264" || v.Container != "TS" || v.Frames != 6 ||
		v.Width != 64 || !slices.Equal(v.RandomAccess, []int{0, 3}) {
		t.Errorf("show --json video: %+v", doc.Video)
	}
}

// TestValidateVideo: validate reports a video finding, with its code, for
// a planted mismatch, reading the stream from the file.
func TestValidateVideo(t *testing.T) {
	ds := testvideo.Instance(t, "1.2.3.72", testvideo.MPEG4HP41, testvideo.Stream(t, "avc.ts"), 2)
	testvideo.SetInt(t, ds, tag.New(0x0028, 0x0010), 52)
	path := filepath.Join(t.TempDir(), "video.dcm")
	if err := os.WriteFile(path, testvideo.File(t, ds), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, skipBulk := range []bool{false, true} {
		report, err := checkFile(path, skipBulk)
		if err != nil {
			t.Fatal(err)
		}
		var codes []string
		for _, f := range report.Findings {
			if f.Rule == validate.RuleVideo {
				codes = append(codes, f.Code)
			}
		}
		if !slices.Equal(codes, []string{"video-rows-mismatch"}) {
			t.Errorf("skip %v: %v", skipBulk, codes)
		}
	}
}
