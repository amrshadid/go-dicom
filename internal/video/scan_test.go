package video

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// The streams of testdata/video are six frames of 64x48, one I, P or B
// picture each, written by the ffmpeg commands of testdata/video/MANIFEST.
const testdataDir = "../../testdata/video"

func readTestdata(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testdataDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestScanTestdata(t *testing.T) {
	for _, c := range []struct {
		name      string
		codec     Codec
		container Container
		types     string // the picture types in output order, as ffprobe gives them
	}{
		{"mpeg2.ts", MPEG2, TS, "IBPBIP"},
		{"mpeg2.mpg", MPEG2, PS, "IBPBIP"},
		{"avc.ts", AVC, TS, "IBPIBP"},
		{"avc.mp4", AVC, MP4, "IBPIBP"},
		{"avc.264", AVC, ES, "IBPIBP"},
		{"hevc.ts", HEVC, TS, "IBPIBP"},
		{"hevc.mp4", HEVC, MP4, "IBPIBP"},
		{"hevc.265", HEVC, ES, "IBPIBP"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := readTestdata(t, c.name)
			s, err := Scan(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				t.Fatal(err)
			}
			if s.Codec != c.codec || s.Container != c.container {
				t.Errorf("found %v in %v, want %v in %v", s.Codec, s.Container, c.codec, c.container)
			}
			if len(s.Frames) != 6 || len(s.Pictures) != 6 {
				t.Errorf("found %d frames of %d pictures, want 6 of 6", len(s.Frames), len(s.Pictures))
			}
			if len(s.Warnings) != 0 || s.ContinuityErrors != 0 {
				t.Errorf("warnings %q, continuity errors %d", s.Warnings, s.ContinuityErrors)
			}
			var w, h int
			switch {
			case s.MPEG2 != nil:
				w, h = s.MPEG2.Width, s.MPEG2.Height
			case s.AVC != nil:
				w, h = s.AVC.Width, s.AVC.Height
			case s.HEVC != nil:
				w, h = s.HEVC.Width, s.HEVC.Height
			}
			if w != 64 || h != 48 {
				t.Errorf("size %dx%d, want 64x48", w, h)
			}
			for i, f := range s.Frames {
				if f.Key != (c.types[i] == 'I') || f.Intra != (c.types[i] == 'I') {
					t.Errorf("frame %d: key %v, intra %v, want type %c", i, f.Key, f.Intra, c.types[i])
				}
			}
		})
	}
}

func TestScanRefusesWhatIsNoVideo(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("not a video at all"), make([]byte, 4096)} {
		if _, err := Scan(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Errorf("%q: no error", b[:min(len(b), 16)])
		}
	}
}

func TestBits(t *testing.T) {
	// 1 | 010 | 011 | 00100 | 00101: ue 0, 1, 2, 3; then se of 00101 is -2.
	b := newBits([]byte{0b10100110, 0b01000010, 0b10000000})
	for i, want := range []uint32{0, 1, 2, 3} {
		if got := b.ue(); got != want {
			t.Fatalf("ue %d: %d, want %d", i, got, want)
		}
	}
	if got := b.se(); got != -2 {
		t.Fatalf("se: %d, want -2", got)
	}
	if b.err != nil {
		t.Fatal(b.err)
	}
	b.u(32)
	if b.err != errBitsEnd {
		t.Fatalf("reading past the end: %v", b.err)
	}
	if b.u(1) != 0 {
		t.Fatal("a read after the end returned a value")
	}
}

func TestUnescape(t *testing.T) {
	got := unescape([]byte{1, 0, 0, 3, 1, 0, 0, 3, 0, 3})
	want := []byte{1, 0, 0, 1, 0, 0, 0, 3}
	if !bytes.Equal(got, want) {
		t.Fatalf("%x, want %x", got, want)
	}
}

func TestRemuxTestdata(t *testing.T) {
	for _, name := range []string{"avc.ts", "avc.264", "hevc.ts", "hevc.265"} {
		t.Run(name, func(t *testing.T) {
			b := readTestdata(t, name)
			var mp4 bytes.Buffer
			if err := RemuxMP4(&mp4, bytes.NewReader(b), int64(len(b))); err != nil {
				t.Fatal(err)
			}
			s, err := Scan(bytes.NewReader(mp4.Bytes()), int64(mp4.Len()))
			if err != nil {
				t.Fatal(err)
			}
			if s.Container != MP4 || len(s.Frames) != 6 || len(s.Warnings) != 0 {
				t.Fatalf("the MP4 holds %d frames in %v, warnings %q", len(s.Frames), s.Container, s.Warnings)
			}
			// Back to Annex B: the same NAL units as the input.
			var es bytes.Buffer
			if err := WriteElementaryStream(&es, bytes.NewReader(mp4.Bytes()), int64(mp4.Len())); err != nil {
				t.Fatal(err)
			}
			var in bytes.Buffer
			if err := WriteElementaryStream(&in, bytes.NewReader(b), int64(len(b))); err != nil {
				t.Fatal(err)
			}
			if a, b := nalsOf(in.Bytes()), nalsOf(es.Bytes()); !equalNALs(a, b) {
				t.Fatalf("%d NAL units in, %d out of the MP4", len(a), len(b))
			}
		})
	}
	b := readTestdata(t, "mpeg2.ts")
	if err := RemuxMP4(io.Discard, bytes.NewReader(b), int64(len(b))); !errors.Is(err, ErrNoRemux) {
		t.Fatalf("MPEG-2: %v, want ErrNoRemux", err)
	}
}

// nalsOf splits an Annex B stream at its start codes, leaving out access
// unit delimiters, which a remux may drop or add.
func nalsOf(b []byte) [][]byte {
	var out [][]byte
	for _, n := range bytes.Split(b, []byte{0, 0, 1}) {
		n = trimNAL(n)
		if len(n) == 0 || n[0]&0x1F == avcAUD || n[0]>>1&0x3F == hevcAUD {
			continue
		}
		out = append(out, n)
	}
	return out
}

func equalNALs(a, b [][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}
