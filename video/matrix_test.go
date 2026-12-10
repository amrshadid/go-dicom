package video

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// matrixStream is one stream of the generated matrix: the ffmpeg arguments
// that write it after the input.
type matrixStream struct {
	name string
	args []string
}

// testSource is ffmpeg's test pattern, 2 seconds at 25 frames per second.
var testSource = []string{"-f", "lavfi", "-i", "testsrc2=size=352x288:rate=25:duration=2"}

// matrix is the plan's probe matrix (MPEG-2 progressive and interlaced in
// ES, PS and TS; H.264 High 4.1 progressive and MBAFF in TS and MP4; HEVC
// Main and Main 10 in TS and MP4), and a few more: MPEG-1, an all-intra
// H.264 stream, bare Annex B streams, audio beside the video.
var matrix = []matrixStream{
	{"m2_prog.m2v", []string{"-c:v", "mpeg2video", "-g", "12", "-bf", "2", "-f", "mpeg2video"}},
	{"m2_prog.mpg", []string{"-c:v", "mpeg2video", "-g", "12", "-bf", "2", "-f", "vob"}},
	{"m2_prog.ts", []string{"-c:v", "mpeg2video", "-g", "12", "-bf", "2", "-f", "mpegts"}},
	{"m2_int.m2v", []string{"-c:v", "mpeg2video", "-g", "12", "-bf", "2", "-flags", "+ildct+ilme", "-vf", "setfield=tff", "-f", "mpeg2video"}},
	{"m2_int.mpg", []string{"-c:v", "mpeg2video", "-g", "12", "-bf", "2", "-flags", "+ildct+ilme", "-vf", "setfield=tff", "-f", "vob"}},
	{"m2_int.ts", []string{"-c:v", "mpeg2video", "-g", "12", "-bf", "2", "-flags", "+ildct+ilme", "-vf", "setfield=tff", "-f", "mpegts"}},
	{"m1.mpg", []string{"-c:v", "mpeg1video", "-g", "12", "-bf", "2", "-f", "mpeg"}},
	{"avc_prog.ts", []string{"-c:v", "libx264", "-profile:v", "high", "-level", "4.1", "-bf", "3", "-g", "25", "-pix_fmt", "yuv420p", "-f", "mpegts"}},
	{"avc_prog.mp4", []string{"-c:v", "libx264", "-profile:v", "high", "-level", "4.1", "-bf", "3", "-g", "25", "-pix_fmt", "yuv420p", "-f", "mp4"}},
	{"avc_mbaff.ts", []string{"-c:v", "libx264", "-profile:v", "high", "-level", "4.1", "-bf", "3", "-g", "25", "-flags", "+ildct+ilme", "-x264opts", "interlaced=1:tff=1", "-pix_fmt", "yuv420p", "-f", "mpegts"}},
	{"avc_mbaff.mp4", []string{"-c:v", "libx264", "-profile:v", "high", "-level", "4.1", "-bf", "3", "-g", "25", "-flags", "+ildct+ilme", "-x264opts", "interlaced=1:tff=1", "-pix_fmt", "yuv420p", "-f", "mp4"}},
	{"avc.264", []string{"-c:v", "libx264", "-bf", "3", "-f", "h264"}},
	{"avc_intra.264", []string{"-c:v", "libx264", "-x264opts", "keyint=1", "-f", "h264"}},
	{"hevc.ts", []string{"-c:v", "libx265", "-x265-params", "log-level=error", "-pix_fmt", "yuv420p", "-f", "mpegts"}},
	{"hevc.mp4", []string{"-c:v", "libx265", "-x265-params", "log-level=error", "-pix_fmt", "yuv420p", "-tag:v", "hvc1", "-f", "mp4"}},
	{"hevc10.ts", []string{"-c:v", "libx265", "-x265-params", "log-level=error", "-pix_fmt", "yuv420p10le", "-profile:v", "main10", "-f", "mpegts"}},
	{"hevc10.mp4", []string{"-c:v", "libx265", "-x265-params", "log-level=error", "-pix_fmt", "yuv420p10le", "-profile:v", "main10", "-tag:v", "hvc1", "-f", "mp4"}},
	{"hevc.265", []string{"-c:v", "libx265", "-x265-params", "log-level=error", "-f", "hevc"}},
}

// writeMatrix writes the matrix into dir with ffmpeg and returns the paths
// by name. It skips the test when ffmpeg is not installed.
func writeMatrix(t *testing.T, dir string) map[string]string {
	t.Helper()
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	out := map[string]string{}
	for _, m := range matrix {
		path := filepath.Join(dir, m.name)
		args := append([]string{"-v", "error", "-y"}, testSource...)
		args = append(args, m.args...)
		args = append(args, path)
		if msg, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v: %s", m.name, err, msg)
		}
		out[m.name] = path
	}
	// A stream with audio beside the video, which is counted and passed by.
	audio := filepath.Join(dir, "avc_audio.ts")
	args := append([]string{"-v", "error", "-y"}, testSource...)
	args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:v", "libx264", "-c:a", "aac",
		"-f", "mpegts", audio)
	if msg, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg avc_audio.ts: %v: %s", err, msg)
	}
	out["avc_audio.ts"] = audio
	return out
}

// ffprobeStream is what ffprobe reports of a stream's first video stream.
type ffprobeStream struct {
	Codec        string `json:"codec_name"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	PixFmt       string `json:"pix_fmt"`
	ReadFrames   string `json:"nb_read_frames"`
	FrameRate    string `json:"r_frame_rate"`
	AvgRate      string `json:"avg_frame_rate"`
	FieldOrder   string `json:"field_order"`
	Profile      string `json:"profile"`
	CodecType    string `json:"codec_type"`
	PictureTypes []string
}

// ffprobe runs ffprobe on a file for its streams, counting frames.
func ffprobe(t *testing.T, path string) []ffprobeStream {
	t.Helper()
	out, err := exec.Command(outsidetools.FFmpeg(t, "ffprobe"), "-v", "error", "-count_frames",
		"-show_entries", "stream=codec_name,codec_type,width,height,pix_fmt,nb_read_frames,r_frame_rate,avg_frame_rate,field_order,profile",
		"-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var v struct {
		Streams []ffprobeStream `json:"streams"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	return v.Streams
}

// ffprobeKeyFrames lists the frames ffprobe decodes as key frames and
// I-pictures, counted from 0 in output order.
func ffprobeFrameTypes(t *testing.T, path string) (types []string, keys []int) {
	t.Helper()
	out, err := exec.Command(outsidetools.FFmpeg(t, "ffprobe"), "-v", "error", "-select_streams", "v:0",
		"-show_entries", "frame=pict_type,key_frame", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatalf("ffprobe frames %s: %v", path, err)
	}
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(strings.TrimRight(line, ","), ",")
		if len(f) < 2 {
			continue
		}
		if f[0] == "1" {
			keys = append(keys, i)
		}
		types = append(types, f[1])
	}
	return types, keys
}

// pixFmt is what ffprobe's pix_fmt says of chroma and bit depth.
func pixFmt(f string) (chroma string, depth int) {
	depth = 8
	switch {
	case strings.HasPrefix(f, "yuv420p"), strings.HasPrefix(f, "yuvj420p"):
		chroma = "4:2:0"
	case strings.HasPrefix(f, "yuv422p"), strings.HasPrefix(f, "yuvj422p"):
		chroma = "4:2:2"
	case strings.HasPrefix(f, "yuv444p"):
		chroma = "4:4:4"
	case strings.HasPrefix(f, "gray"):
		chroma = "4:0:0"
	}
	if i := strings.Index(f, "p1"); i >= 0 {
		depth, _ = strconv.Atoi(strings.TrimRight(f[i+1:], "lebe"))
	}
	return chroma, depth
}

// TestProbeAgreesWithFFprobe: on every stream of the generated matrix,
// Probe agrees with ffprobe on the width and height, the chroma format and
// bit depth ffprobe's pix_fmt gives, the frames counted by decoding them
// (nb_read_frames, which counts a field pair once), the frame rate, whether
// the stream is interlaced, and which frames are key frames, in output
// order. ffprobe is ffmpeg's own demuxer and decoder, written apart from
// this package.
func TestProbeAgreesWithFFprobe(t *testing.T) {
	files := writeMatrix(t, t.TempDir())
	for name, path := range files {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := Probe(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			var video *ffprobeStream
			audio := 0
			streams := ffprobe(t, path)
			for i := range streams {
				switch streams[i].CodecType {
				case "video":
					if video == nil {
						video = &streams[i]
					}
				case "audio":
					audio++
				}
			}
			if video == nil {
				t.Fatal("ffprobe finds no video stream")
			}
			if info.Width != video.Width || info.Height != video.Height {
				t.Errorf("size %dx%d, ffprobe %dx%d", info.Width, info.Height, video.Width, video.Height)
			}
			chroma, depth := pixFmt(video.PixFmt)
			if info.ChromaFormat != chroma || info.BitDepth != depth {
				t.Errorf("chroma %s depth %d, ffprobe pix_fmt %s", info.ChromaFormat, info.BitDepth, video.PixFmt)
			}
			if n, _ := strconv.Atoi(video.ReadFrames); info.Frames != n {
				t.Errorf("%d frames, ffprobe reads %d", info.Frames, n)
			}
			// r_frame_rate is the rate ffmpeg guesses every timestamp can be
			// written at, which its raw H.264 and MPEG-1 demuxers give as the
			// field rate; avg_frame_rate is the frames over the duration.
			if rate := strconv.Itoa(info.FrameRateNum) + "/" + strconv.Itoa(info.FrameRateDen); rate != video.FrameRate &&
				rate != video.AvgRate {
				t.Errorf("frame rate %s, ffprobe %s (average %s)", rate, video.FrameRate, video.AvgRate)
			}
			interlaced := video.FieldOrder != "progressive" && video.FieldOrder != "unknown" && video.FieldOrder != ""
			if info.Interlaced != interlaced {
				t.Errorf("interlaced %v, ffprobe field_order %q", info.Interlaced, video.FieldOrder)
			}
			if info.AudioStreams != audio {
				t.Errorf("%d audio streams, ffprobe %d", info.AudioStreams, audio)
			}
			types, keys := ffprobeFrameTypes(t, path)
			if len(types) == info.Frames {
				var intra []int
				for i, ty := range types {
					if ty == "I" {
						intra = append(intra, i)
					}
				}
				if !equalInts(info.IntraFrames, intra) {
					t.Errorf("intra frames %v, ffprobe's I frames %v", info.IntraFrames, intra)
				}
				if !equalInts(info.RandomAccess, keys) {
					t.Errorf("random access frames %v, ffprobe's key frames %v", info.RandomAccess, keys)
				}
			}
			if len(info.Warnings) > 0 {
				t.Errorf("warnings: %v", info.Warnings)
			}
		})
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
