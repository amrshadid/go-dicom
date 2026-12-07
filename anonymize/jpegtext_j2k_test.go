package anonymize

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpeg2000"
	"github.com/amrshadid/go-dicom/dataset"
)

// plantedText is the text the tests hide in codestreams.
const plantedText = "PLANTED-PATIENT-NAME DOE^JANE"

// j2kComment is a COM segment (ISO/IEC 15444-1 A.9.2) holding text: Rcom 1
// says Latin text.
func j2kComment(text string) []byte {
	seg := []byte{0xFF, 0x64, 0, 0, 0, 1}
	seg = append(seg, text...)
	binary.BigEndian.PutUint16(seg[2:], uint16(len(seg)-2))
	return seg
}

// j2kTestImage is a noisy 8-bit gray image.
func j2kTestImage() *jpeg2000.Image {
	const w, h = 64, 48
	plane := make([]int32, w*h)
	state := uint32(777)
	for i := range plane {
		state = state*1664525 + 1013904223
		plane[i] = int32(state>>24) ^ int32(i%w)
		plane[i] &= 0xFF
	}
	return &jpeg2000.Image{Width: w, Height: h, Components: [][]int32{plane}, Depths: []int{8}, Signed: []bool{false}}
}

// plantJ2KComments returns the codestream with a COM of plantedText put at
// the end of the main header and into the header of every tile-part, and
// with the Psot of each tile-part and the entries of a TLM marker, when it
// has one, corrected so that the result is a well-formed codestream. This
// only builds the test's input: it walks the segments of a codestream the
// encoder of this repository wrote, and reads nothing it did not write.
func plantJ2KComments(t *testing.T, cs []byte) []byte {
	t.Helper()
	com := j2kComment(plantedText)
	pos, tlm := 2, -1
	for binary.BigEndian.Uint16(cs[pos:]) != 0xFF90 {
		if binary.BigEndian.Uint16(cs[pos:]) == 0xFF55 {
			tlm = pos
		}
		pos += 2 + int(binary.BigEndian.Uint16(cs[pos+2:]))
	}
	mainEnd := pos
	out := append([]byte{}, cs[:mainEnd]...)
	out = append(out, com...)
	for part := 0; pos < len(cs) && binary.BigEndian.Uint16(cs[pos:]) == 0xFF90; part++ {
		psot := int(binary.BigEndian.Uint32(cs[pos+6:]))
		if psot == 0 {
			t.Fatal("the encoder wrote a tile-part with Psot 0")
		}
		start := len(out)
		out = append(out, cs[pos:pos+12]...)
		out = append(out, com...)
		out = append(out, cs[pos+12:pos+psot]...)
		binary.BigEndian.PutUint32(out[start+6:], uint32(psot+len(com)))
		if tlm >= 0 {
			// Ztlm, Stlm (32-bit lengths, no tile indexes), then one length
			// for each tile-part.
			at := tlm + 6 + 4*part
			binary.BigEndian.PutUint32(out[at:], uint32(psot+len(com)))
		}
		pos += psot
	}
	return append(out, cs[pos:]...)
}

// j2kCases are the codestreams of the tests: Part 1 and HT, a tile-part and
// a TLM marker with several tile-parts.
var j2kCases = []struct {
	name   string
	syntax string
	opts   jpeg2000.EncodeOptions
	tlm    bool
}{
	{"JPEG 2000", compress.JPEG2000Lossless, jpeg2000.EncodeOptions{}, false},
	{"JPEG 2000 with TLM", compress.JPEG2000Lossless, jpeg2000.EncodeOptions{RPCL: true}, true},
	{"HTJ2K", compress.HTJ2KLossless, jpeg2000.EncodeOptions{HighThroughput: true}, false},
	{"HTJ2K with TLM", compress.HTJ2KLosslessRPCL, jpeg2000.EncodeOptions{HighThroughput: true, RPCL: true}, true},
}

// j2kDataset is a data set holding one frame.
func j2kDataset(t *testing.T, syntax string, frame []byte) *dataset.Dataset {
	t.Helper()
	ds, _ := noisyJPEGImage(t, 1, 48, 64, func(*dataset.Dataset) error { return nil })
	ds.SetTransferSyntaxUID(syntax)
	setFrames(t, ds, [][]byte{append([]byte{}, frame...)})
	return ds
}

// opjDecode decodes a codestream with opj_decompress to a PGM and returns
// its bytes, or skips the test where OpenJPEG is not installed.
func opjDecode(t *testing.T, cs []byte) []byte {
	t.Helper()
	tool, err := exec.LookPath("opj_decompress")
	if err != nil {
		if os.Getenv("GODICOM_REQUIRE_INTEROP") != "" {
			t.Fatalf("GODICOM_REQUIRE_INTEROP is set but opj_decompress is not available: %v", err)
		}
		t.Skipf("opj_decompress is not available: %v", err)
	}
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.j2k"), filepath.Join(dir, "out.pgm")
	if err := os.WriteFile(in, cs, 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command(tool, "-i", in, "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("opj_decompress: %v: %s", err, msg)
	}
	pgm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return pgm
}

// decodeJ2K decodes a codestream with this repository's decoder.
func decodeJ2K(t *testing.T, cs []byte) [][]int32 {
	t.Helper()
	parsed, err := jpeg2000.ParseCodestream(cs)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg2000.Decode(parsed)
	if err != nil {
		t.Fatal(err)
	}
	return img.Components
}

// TestRemoveJPEGTextTakesCommentsOutOfJ2K proves what RemoveJPEGText does to
// JPEG 2000 and HTJ2K codestreams that have a COM segment in the main header
// and in the header of every tile-part: JPEGSegmentText reports them; after
// removal the frame holds none of the planted bytes, JPEGSegmentText finds
// nothing, and this package's decoder and OpenJPEG's opj_decompress both
// return the samples they returned before. Without a TLM marker the segments
// are cut out and the Psot of each tile-part is rewritten, so the result is
// the codestream the encoder wrote, byte for byte; with one the text is
// zeroed in place and the length is kept, so the lengths TLM lists still
// hold.
func TestRemoveJPEGTextTakesCommentsOutOfJ2K(t *testing.T) {
	for _, c := range j2kCases {
		t.Run(c.name, func(t *testing.T) {
			original, err := jpeg2000.EncodeWithOptions(j2kTestImage(), c.opts)
			if err != nil {
				t.Fatal(err)
			}
			planted := plantJ2KComments(t, original)
			if got := len(planted) - len(original); got < 2*len(j2kComment(plantedText)) {
				t.Fatalf("the test planted only %d bytes", got)
			}
			ds := j2kDataset(t, c.syntax, planted)

			found, err := JPEGSegmentText(ds)
			if err != nil {
				t.Fatal(err)
			}
			if len(found) < 2 {
				t.Fatalf("JPEGSegmentText found %d segments, want the main header's and each tile-part's", len(found))
			}
			for _, s := range found {
				if s.Name() != "COM" || s.Text != plantedText {
					t.Errorf("reported %s %q, want COM %q", s.Name(), s.Text, plantedText)
				}
			}

			removed, err := RemoveJPEGText(ds)
			if err != nil {
				t.Fatal(err)
			}
			if len(removed) != len(found) {
				t.Errorf("removed reports %d segments, reading found %d", len(removed), len(found))
			}
			frames := frameBytes(t, ds)
			clean := bytes.TrimRight(frames[0], "\x00")
			if bytes.Contains(frames[0], []byte("PLANTED")) || bytes.Contains(frames[0], []byte("DOE")) {
				t.Error("the frame still holds the planted text")
			}
			if left, err := JPEGSegmentText(ds); err != nil || len(left) != 0 {
				t.Errorf("after removal JPEGSegmentText = %v, %v", left, err)
			}
			if c.tlm {
				if len(clean) != len(planted) {
					t.Errorf("with TLM the length changed: %d, was %d", len(clean), len(planted))
				}
			} else if !bytes.Equal(clean, original) {
				t.Errorf("the frame is not the codestream the encoder wrote: %d bytes, want %d", len(clean), len(original))
			}

			want, got := decodeJ2K(t, original), decodeJ2K(t, frames[0])
			for i := range want {
				for j := range want[i] {
					if want[i][j] != got[i][j] {
						t.Fatalf("component %d sample %d decodes to %d, was %d", i, j, got[i][j], want[i][j])
					}
				}
			}
			if !bytes.Equal(opjDecode(t, planted), opjDecode(t, frames[0])) {
				t.Error("OpenJPEG decodes the cleaned frame to other samples")
			}
		})
	}
}

// TestRemoveJPEGTextNamesWhatItDoesNotSearch proves a transfer syntax whose
// segments are not read, video here, returns an error naming that and leaves
// the data set alone, that a JPEG 2000 frame inside a JP2 container (whose
// boxes are not read) does the same, and that native pixel data and a data
// set without pixels return nothing and no error.
func TestRemoveJPEGTextNamesWhatItDoesNotSearch(t *testing.T) {
	frame := []byte{0, 0, 1, 0xB3, 0, 0, 0, 0}
	ds := j2kDataset(t, "1.2.840.10008.1.2.4.100", frame)
	before, _ := ds.RawPixelData()
	if _, err := RemoveJPEGText(ds); !errors.Is(err, ErrJPEGSegmentsNotSearched) {
		t.Errorf("MPEG-2: error = %v, want ErrJPEGSegmentsNotSearched", err)
	}
	if _, err := JPEGSegmentText(ds); !errors.Is(err, ErrJPEGSegmentsNotSearched) {
		t.Errorf("MPEG-2, reading: error = %v, want ErrJPEGSegmentsNotSearched", err)
	}
	if after, _ := ds.RawPixelData(); !bytes.Equal(before, after) {
		t.Error("the refusal changed the pixel data")
	}

	cs, err := jpeg2000.Encode(j2kTestImage())
	if err != nil {
		t.Fatal(err)
	}
	jp2 := []byte{0, 0, 0, 12, 'j', 'P', ' ', ' ', 0x0D, 0x0A, 0x87, 0x0A}
	jp2 = binary.BigEndian.AppendUint32(jp2, uint32(8+len(cs)))
	jp2 = append(append(jp2, "jp2c"...), cs...)
	ds = j2kDataset(t, compress.JPEG2000Lossless, jp2)
	if _, err := RemoveJPEGText(ds); !errors.Is(err, ErrJPEGSegmentsNotSearched) {
		t.Errorf("JP2 container: error = %v, want ErrJPEGSegmentsNotSearched", err)
	}

	// A deflated frame is raw deflate of native bytes, which has no field
	// that holds text, as RLE has none.
	ds = j2kDataset(t, compress.DeflatedImageFrameCompression, []byte{0x03, 0x00})
	if segs, err := RemoveJPEGText(ds); err != nil || len(segs) != 0 {
		t.Errorf("deflated frames: %v, %v", segs, err)
	}
	if segs, err := JPEGSegmentText(dataset.NewDataset()); err != nil || len(segs) != 0 {
		t.Errorf("no pixel data: %v, %v", segs, err)
	}
}

// jxlBox is an ISO BMFF box.
func jxlBox(typ string, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(out, typ...), body...)
}

// TestRemoveJPEGTextStripsJPEGXLMetadataBoxes proves a JPEG XL frame in a
// container, which PS3.5 8.2.15 does not exclude, loses its Exif, XML, JUMBF
// and JPEG reconstruction boxes, and keeps the signature, the file type and
// the codestream, so that it decodes to the same samples; and that a bare
// codestream, which has no boxes, is left byte for byte as it was.
func TestRemoveJPEGTextStripsJPEGXLMetadataBoxes(t *testing.T) {
	src, _ := noisyJPEGImage(t, 1, 48, 64, func(ds *dataset.Dataset) error { return ds.CompressJPEGXLLosslessInPlace() })
	bare := frameBytes(t, src)[0]
	bare = bytes.TrimRight(bare, "\x00")

	signature := []byte{0, 0, 0, 0x0C, 'J', 'X', 'L', ' ', 0x0D, 0x0A, 0x87, 0x0A}
	file := append([]byte{}, signature...)
	file = append(file, jxlBox("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))...)
	file = append(file, jxlBox("Exif", []byte("\x00\x00\x00\x00Exif "+plantedText))...)
	file = append(file, jxlBox("jxlc", bare)...)
	file = append(file, jxlBox("xml ", []byte("<x:xmpmeta>"+plantedText+"</x:xmpmeta>"))...)
	file = append(file, jxlBox("jumb", []byte(plantedText))...)
	file = append(file, jxlBox("jbrd", []byte(plantedText))...)

	ds := j2kDataset(t, compress.JPEGXLLossless, file)
	found, err := JPEGSegmentText(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 4 {
		t.Fatalf("JPEGSegmentText found %d boxes, want 4", len(found))
	}
	if _, err := RemoveJPEGText(ds); err != nil {
		t.Fatal(err)
	}
	frames := frameBytes(t, ds)
	if bytes.Contains(frames[0], []byte("DOE")) || bytes.Contains(frames[0], []byte("Exif ")) {
		t.Error("the frame still holds a metadata box")
	}
	if left, err := JPEGSegmentText(ds); err != nil || len(left) != 0 {
		t.Errorf("after removal JPEGSegmentText = %v, %v", left, err)
	}
	want, err := compress.NewJPEGXLDecompressor().Decompress(bare)
	if err != nil {
		t.Fatal(err)
	}
	got, err := compress.NewJPEGXLDecompressor().Decompress(frames[0])
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("the cleaned frame decodes to other samples (%v)", err)
	}

	only := j2kDataset(t, compress.JPEGXLLossless, bare)
	before, _ := only.RawPixelData()
	if segs, err := RemoveJPEGText(only); err != nil || len(segs) != 0 {
		t.Errorf("a bare codestream: %v, %v", segs, err)
	}
	if after, _ := only.RawPixelData(); !bytes.Equal(before, after) {
		t.Error("a bare codestream was rewritten")
	}
}
