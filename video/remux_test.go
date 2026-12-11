package video

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// framemd5 is the MD5 of every decoded frame of a file, by ffmpeg, with the
// timestamps left out: the pictures a decoder makes of it.
func framemd5(t *testing.T, path string) []string {
	t.Helper()
	out, err := exec.Command(outsidetools.FFmpeg(t, "ffmpeg"), "-v", "error", "-i", path, "-map", "0:v:0",
		"-f", "framemd5", "-").Output()
	if err != nil {
		t.Fatalf("ffmpeg framemd5 %s: %v", path, err)
	}
	var sums []string
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ",")
		sums = append(sums, strings.TrimSpace(f[len(f)-1]))
	}
	return sums
}

// packets lists what ffprobe reads of each video packet: its presentation
// and decoding times and whether it is a key frame.
func packets(t *testing.T, path string) []string {
	t.Helper()
	out, err := exec.Command(outsidetools.FFmpeg(t, "ffprobe"), "-v", "error", "-select_streams", "v:0",
		"-show_entries", "packet=pts_time,dts_time,flags", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatalf("ffprobe packets %s: %v", path, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], ",")
	}
	return lines
}

// TestRemuxMP4AgreesWithFFmpeg: H.264 and H.265 streams held in a
// transport stream, and bare, remuxed to fragmented MP4, read in ffprobe
// without an error; ffmpeg decodes the same pictures from the MP4 as from
// the input (framemd5 of every frame), and from a transport stream every
// packet keeps its times and key flag. Comparing the packets themselves
// cannot work: MP4 carries NAL units behind lengths and a transport stream
// behind start codes. The NAL units are compared byte for byte by turning
// the MP4 back into an elementary stream, which must equal the input's.
func TestRemuxMP4AgreesWithFFmpeg(t *testing.T) {
	dir := t.TempDir()
	files := writeMatrix(t, dir)
	for _, name := range []string{"avc_prog.ts", "avc_mbaff.ts", "avc_audio.ts", "hevc.ts", "hevc10.ts", "avc.264", "hevc.265"} {
		t.Run(name, func(t *testing.T) {
			in := files[name]
			data, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			var mp4 bytes.Buffer
			if err := RemuxMP4(&mp4, bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, name+".mp4")
			if err := os.WriteFile(out, mp4.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			if msg, err := exec.Command(outsidetools.FFmpeg(t, "ffprobe"), "-v", "error", "-show_streams", out).CombinedOutput(); err != nil ||
				bytes.Contains(msg, []byte("rror")) {
				t.Fatalf("ffprobe of the MP4: %v: %s", err, msg)
			}
			a, b := framemd5(t, in), framemd5(t, out)
			if len(a) == 0 || strings.Join(a, " ") != strings.Join(b, " ") {
				t.Errorf("the MP4 decodes to %d frames that differ from the input's %d", len(b), len(a))
			}
			if strings.HasSuffix(name, ".ts") {
				pa, pb := packets(t, in), packets(t, out)
				if strings.Join(pa, "\n") != strings.Join(pb, "\n") {
					t.Errorf("packets differ:\ninput %v\nmp4   %v", head(pa), head(pb))
				}
			}
			// The NAL units, byte for byte: the elementary stream of the MP4
			// against the input's.
			var esIn, esOut bytes.Buffer
			if err := WriteElementaryStream(&esIn, bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatal(err)
			}
			if err := WriteElementaryStream(&esOut, bytes.NewReader(mp4.Bytes()), int64(mp4.Len())); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(nalUnits(esIn.Bytes()), nalUnits(esOut.Bytes())) {
				t.Error("the NAL units of the MP4 differ from the input's")
			}
		})
	}
}

// nalUnits is an Annex B stream with every start code and the zero bytes
// before it made one separator, so two streams that differ only in start
// code lengths compare equal.
func nalUnits(es []byte) []byte {
	var out []byte
	for _, part := range bytes.Split(es, []byte{0, 0, 1}) {
		part = bytes.TrimRight(part, "\x00")
		if len(part) == 0 {
			continue
		}
		out = append(out, '|')
		out = append(out, part...)
	}
	return out
}

func head(s []string) []string {
	if len(s) > 6 {
		return s[:6]
	}
	return s
}

// TestRemuxMP4RefusesMPEG2: MPEG-2 video is not remuxed into MP4, typed.
func TestRemuxMP4RefusesMPEG2(t *testing.T) {
	files := writeMatrix(t, t.TempDir())
	data, err := os.ReadFile(files["m2_prog.ts"])
	if err != nil {
		t.Fatal(err)
	}
	err = RemuxMP4(&bytes.Buffer{}, bytes.NewReader(data), int64(len(data)))
	if !errors.Is(err, ErrNoRemux) {
		t.Fatalf("RemuxMP4 of MPEG-2: %v", err)
	}
}

// TestElementaryStreamDecodesAlike: the elementary stream written from every
// stream of the matrix decodes, in ffmpeg, to the same pictures as the
// stream it came from.
func TestElementaryStreamDecodesAlike(t *testing.T) {
	dir := t.TempDir()
	for name, in := range writeMatrix(t, dir) {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			var es bytes.Buffer
			if err := WriteElementaryStream(&es, bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatal(err)
			}
			ext := ".264"
			switch {
			case strings.HasPrefix(name, "hevc"):
				ext = ".265"
			case strings.HasPrefix(name, "m"):
				ext = ".m2v"
			}
			out := filepath.Join(dir, name+".es"+ext)
			if err := os.WriteFile(out, es.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			a, b := framemd5(t, in), framemd5(t, out)
			if len(a) == 0 || strings.Join(a, " ") != strings.Join(b, " ") {
				t.Errorf("the elementary stream decodes to %d frames that differ from the input's %d", len(b), len(a))
			}
		})
	}
}
