package anonymize

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// noisyJPEGImage builds an 8-bit grayscale image of frames of rows by cols
// samples, none of them alike, and compresses it with compressIt. It returns
// the data set and its samples.
func noisyJPEGImage(t testing.TB, frames, rows, cols int, compressIt func(*dataset.Dataset) error) (*dataset.Dataset, []byte) {
	t.Helper()
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	add := func(tg tag.Tag, vr dataelem.VR, value any) {
		if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	us := func(v int) []byte { return binary.LittleEndian.AppendUint16(nil, uint16(v)) }
	add(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7")
	add(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.10.511.9.8")
	add(tag.New(0x0028, 0x0002), dataelem.US, us(1))
	add(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
	if frames > 1 {
		add(tag.New(0x0028, 0x0008), dataelem.IS, fmt.Sprint(frames))
	}
	add(tag.New(0x0028, 0x0010), dataelem.US, us(rows))
	add(tag.New(0x0028, 0x0011), dataelem.US, us(cols))
	add(tag.New(0x0028, 0x0100), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0101), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0102), dataelem.US, us(7))
	add(tag.New(0x0028, 0x0103), dataelem.US, us(0))
	samples := make([]byte, frames*rows*cols)
	state := uint32(12345)
	for i := range samples {
		state = state*1664525 + 1013904223
		samples[i] = byte(state>>24) ^ byte(i%cols)
	}
	add(tag.New(0x7FE0, 0x0010), dataelem.OB, append([]byte(nil), samples...))
	if err := compressIt(ds); err != nil {
		t.Fatal(err)
	}
	return ds, samples
}

func losslessJPEG(ds *dataset.Dataset) error   { return ds.CompressJPEGLosslessInPlace() }
func baselineJPEG(ds *dataset.Dataset) error   { return ds.CompressJPEGBaselineInPlace(90) }
func jpegLSLossless(ds *dataset.Dataset) error { return ds.CompressJPEGLSLosslessInPlace() }

// withSegmentsBeforeScan returns the frame with segments put before its first
// scan header.
func withSegmentsBeforeScan(t testing.TB, frame []byte, segments ...[]byte) []byte {
	t.Helper()
	parsed, err := scanJPEG(frame)
	if err != nil {
		t.Fatal(err)
	}
	var sos int
	for _, s := range parsed.segments {
		if s.marker == 0xDA {
			sos = s.start
			break
		}
	}
	out := append([]byte(nil), frame[:sos]...)
	for _, segment := range segments {
		out = append(out, segment...)
	}
	return append(out, frame[sos:]...)
}

// TestRemoveJPEGTextRemovesJPGnSegments: a JPG0 to JPG13 extension segment
// holds what its writer chose, as an application segment does, and a decoder
// skips it. It is removed and reported, the samples are the same, and the
// JPEG-LS markers 0xF7 and 0xF8 are not taken for one.
func TestRemoveJPEGTextRemovesJPGnSegments(t *testing.T) {
	ds, samples := noisyJPEGImage(t, 2, 24, 24, losslessJPEG)
	frames := frameBytes(t, ds)
	for i := range frames {
		frames[i] = withSegmentsBeforeScan(t, frames[i],
			segmentOf(0xF0, hiddenComment), segmentOf(0xFD, hiddenAfter), segmentOf(0xF3, hiddenExif))
	}
	setFrames(t, ds, frames)

	found, err := JPEGSegmentText(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 6 || found[0].Name() != "JPG0" || found[1].Name() != "JPG13" || found[2].Name() != "JPG3" {
		t.Fatalf("segments found: %v", found)
	}
	removed, err := RemoveJPEGText(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 6 {
		t.Errorf("removed %d segments, want 6", len(removed))
	}
	for i, frame := range frameBytes(t, ds) {
		parsed, err := scanJPEG(frame)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range parsed.segments {
			if s.isText() {
				t.Errorf("frame %d still holds the segment 0xFF%02X", i, s.marker)
			}
		}
	}
	if got, err := ds.DecodedPixelData(); err != nil || !bytes.Equal(got, samples) {
		t.Errorf("the samples changed: %v", err)
	}

	// 0xF7 and 0xF8 are JPEG-LS's frame header and preset parameters.
	ls, _ := noisyJPEGImage(t, 1, 24, 24, jpegLSLossless)
	before := frameBytes(t, ls)[0]
	parsed, _ := scanJPEG(before)
	var sawF7 bool
	for _, s := range parsed.segments {
		if s.marker == 0xF7 {
			sawF7 = true
			if s.isText() {
				t.Error("a JPEG-LS start of frame is taken for a JPGn segment")
			}
		}
	}
	if !sawF7 {
		t.Fatal("the JPEG-LS frame has no 0xF7 segment")
	}
	if _, err := RemoveJPEGText(ls); err != nil {
		t.Fatal(err)
	}
	if after := frameBytes(t, ls)[0]; !bytes.Equal(after, before) {
		t.Error("a JPEG-LS frame with nothing to remove was changed")
	}
}

// TestRemoveJPEGTextCutsMrfxToItsFiveBytes: the HP color transform extension
// is "mrfx" and one byte. Whatever follows is room for text and goes.
func TestRemoveJPEGTextCutsMrfxToItsFiveBytes(t *testing.T) {
	ds, samples := noisyJPEGImage(t, 1, 24, 24, jpegLSLossless)
	frames := frameBytes(t, ds)
	frames[0] = withSegmentsBeforeScan(t, frames[0], segmentOf(0xE8, "mrfx\x00"+hiddenComment))
	setFrames(t, ds, frames)
	if _, err := RemoveJPEGText(ds); err != nil {
		t.Fatal(err)
	}
	after := frameBytes(t, ds)[0]
	parsed, err := scanJPEG(after)
	if err != nil {
		t.Fatal(err)
	}
	var payloads []string
	for _, s := range parsed.segments {
		if s.isText() {
			payloads = append(payloads, string(after[s.start+4:s.end]))
		}
	}
	if len(payloads) != 1 || payloads[0] != "mrfx\x00" {
		t.Errorf("segments left %q, want only mrfx and its one byte", payloads)
	}
	if got, err := ds.DecodedPixelData(); err != nil || !bytes.Equal(got, samples) {
		t.Errorf("the samples changed: %v", err)
	}
}

// TestRemoveJPEGTextRefusesSegmentsLongerThanTheirContents: a table or header
// segment may declare more bytes than it defines, and the rest is room for
// text no decoder reads. Each kind is refused with ErrJPEGSegmentOverlong and
// the data set is left as it was; the same frame without the extra bytes is
// cleaned.
func TestRemoveJPEGTextRefusesSegmentsLongerThanTheirContents(t *testing.T) {
	cases := []struct {
		name     string
		marker   byte
		compress func(*dataset.Dataset) error
	}{
		{"DQT", 0xDB, baselineJPEG},
		{"DHT", 0xC4, baselineJPEG},
		{"SOF0", 0xC0, baselineJPEG},
		{"SOS", 0xDA, baselineJPEG},
		{"SOF3", 0xC3, losslessJPEG},
		{"SOF55", 0xF7, jpegLSLossless},
	}
	for _, c := range cases {
		ds, _ := noisyJPEGImage(t, 1, 24, 24, c.compress)
		frame := frameBytes(t, ds)[0]
		parsed, err := scanJPEG(frame)
		if err != nil {
			t.Fatal(err)
		}
		if len(parsed.overlong) != 0 {
			t.Fatalf("%s: the encoder's own frame is said to be overlong: %v", c.name, parsed.overlong)
		}
		// With a comment to remove, so that a clean frame would change.
		clean := withSegmentsBeforeScan(t, frame, segmentOf(0xFE, hiddenComment))
		setFrames(t, ds, [][]byte{clean})
		if _, err := RemoveJPEGText(ds); err != nil {
			t.Fatalf("%s: a frame that is well formed was refused: %v", c.name, err)
		}

		ds, _ = noisyJPEGImage(t, 1, 24, 24, c.compress)
		frame = frameBytes(t, ds)[0]
		parsed, _ = scanJPEG(frame)
		var padded []byte
		for _, s := range parsed.segments {
			if s.marker == c.marker {
				length := int(binary.BigEndian.Uint16(frame[s.start+2:])) + len(hiddenAfter)
				padded = append(padded, frame[:s.start+2]...)
				padded = binary.BigEndian.AppendUint16(padded, uint16(length))
				padded = append(padded, frame[s.start+4:s.end]...)
				padded = append(padded, hiddenAfter...)
				padded = append(padded, frame[s.end:]...)
				break
			}
		}
		if padded == nil {
			t.Fatalf("%s: the frame has no such segment", c.name)
		}
		padded = withSegmentsBeforeScan(t, padded, segmentOf(0xFE, hiddenComment))
		setFrames(t, ds, [][]byte{padded})
		want := frameBytes(t, ds)[0]
		_, err = RemoveJPEGText(ds)
		if !errors.Is(err, ErrJPEGSegmentOverlong) {
			t.Errorf("%s: error %v, want one wrapping ErrJPEGSegmentOverlong", c.name, err)
		}
		if got := frameBytes(t, ds)[0]; !bytes.Equal(got, want) {
			t.Errorf("%s: a refused frame was changed", c.name)
		}
	}
}

// TestRemoveJPEGTextFromReadsTheFile: the frames of an image left in its
// file are cleaned a frame at a time from a reader, to the Pixel Data that
// RemoveJPEGText gives for the same image held whole, and a frame with
// nothing to remove leaves the value in the file.
func TestRemoveJPEGTextFromReadsTheFile(t *testing.T) {
	build := func() *dataset.Dataset {
		ds, _ := noisyJPEGImage(t, 3, 24, 24, losslessJPEG)
		frames := frameBytes(t, ds)
		for i := range frames {
			frames[i] = withSegmentsBeforeScan(t, frames[i], segmentOf(0xFE, hiddenComment), segmentOf(0xE1, hiddenExif))
		}
		setFrames(t, ds, frames)
		return ds
	}
	whole := build()
	wantReport, err := RemoveJPEGText(whole)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := whole.Get(tag.New(0x7FE0, 0x0010))
	wantBytes, _ := want.Bytes()

	path := filepath.Join(t.TempDir(), "in.dcm")
	writeDICOM(t, build(), path)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		t.Fatal(err)
	}
	inFile, err := df.GetDatasetWithValuesInFile()
	if err != nil {
		t.Fatal(err)
	}
	frames, err := df.FrameReader(df.ValueSource(f))
	if err != nil {
		t.Fatal(err)
	}
	report, err := RemoveJPEGTextFrom(inFile, frames)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := inFile.Get(tag.New(0x7FE0, 0x0010))
	gotBytes, ok := got.Bytes()
	if !ok || !bytes.Equal(gotBytes, wantBytes) {
		t.Errorf("the Pixel Data is %d bytes (held: %v), want the %d bytes RemoveJPEGText gives", len(gotBytes), ok, len(wantBytes))
	}
	if len(report) != len(wantReport) || len(report) != 6 {
		t.Errorf("reported %d segments, want %d", len(report), len(wantReport))
	}

	// Nothing to remove: the data set still has its Pixel Data in the file.
	clean, _ := noisyJPEGImage(t, 2, 24, 24, losslessJPEG)
	cleanPath := filepath.Join(t.TempDir(), "clean.dcm")
	writeDICOM(t, clean, cleanPath)
	cf, err := os.Open(cleanPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cf.Close() }()
	cdf, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(cf), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		t.Fatal(err)
	}
	cds, err := cdf.GetDatasetWithValuesInFile()
	if err != nil {
		t.Fatal(err)
	}
	cframes, err := cdf.FrameReader(cdf.ValueSource(cf))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveJPEGTextFrom(cds, cframes); err != nil {
		t.Fatal(err)
	}
	element, _ := cds.Get(tag.New(0x7FE0, 0x0010))
	if _, inFile := element.GetValue().(dataelem.ValueInFile); !inFile {
		t.Errorf("a frame with nothing to remove left the Pixel Data as %T, not in the file", element.GetValue())
	}
}

// TestRemoveJPEGTextRemovesJPGAndReservedMarkers: a segment of the JPG marker
// (0xFFC8) or of one of the reserved markers 0xFF02 to 0xFFBF holds whatever its
// writer put there and is skipped by a decoder by its length. Each is reported,
// by name, and removed, and the samples are the same.
func TestRemoveJPEGTextRemovesJPGAndReservedMarkers(t *testing.T) {
	for _, c := range []struct {
		marker byte
		name   string
	}{{0xC8, "JPG"}, {0x02, "RES02"}, {0x7F, "RES7F"}, {0xBF, "RESBF"}} {
		ds, samples := noisyJPEGImage(t, 1, 24, 24, losslessJPEG)
		frames := frameBytes(t, ds)
		frames[0] = withSegmentsBeforeScan(t, frames[0], segmentOf(c.marker, "PATIENT^JOHN 19700101 MRN12345"))
		setFrames(t, ds, frames)

		found, err := JPEGSegmentText(ds)
		if err != nil || len(found) != 1 || found[0].Name() != c.name || found[0].Text == "" {
			t.Fatalf("%s: found %v, %v", c.name, found, err)
		}
		removed, err := RemoveJPEGText(ds)
		if err != nil || len(removed) != 1 || removed[0].Kept {
			t.Fatalf("%s: removed %v, %v", c.name, removed, err)
		}
		after, err := JPEGSegmentText(ds)
		if err != nil || len(after) != 0 {
			t.Errorf("%s: still there: %v, %v", c.name, after, err)
		}
		if got, err := ds.DecodedPixelData(); err != nil || !bytes.Equal(got, samples) {
			t.Errorf("%s: the samples changed: %v", c.name, err)
		}
	}
}

// TestRemoveJPEGTextChecksTheOtherSegments: the arithmetic conditioning table
// (DAC), the number of lines (DNL), the hierarchical frame header (DHP), the
// expand segment (EXP) and the JPEG-LS mapping table (LSE types 2 and 3) are
// kept, being what a decoder reads, and refused with ErrJPEGSegmentOverlong
// when their length holds more than they define. LSE of a type this does not
// know the layout of is refused as well. The well formed ones are left in
// place.
func TestRemoveJPEGTextChecksTheOtherSegments(t *testing.T) {
	const note = "PATIENT^JOHN"
	good := []struct {
		name    string
		segment []byte
	}{
		{"DAC", segmentOf(0xCC, "\x00\x11\x10\x05")},
		{"DNL", segmentOf(0xDC, "\x00\x10")},
		{"EXP", segmentOf(0xDF, "\x11")},
		{"DHP", segmentOf(0xDE, "\x08\x00\x10\x00\x10\x01\x01\x11\x00")},
		{"LSE type 2", segmentOf(0xF8, "\x02\x01\x02\x00\x01\x00\x02")},
	}
	bad := []struct {
		name    string
		segment []byte
	}{
		{"DAC", segmentOf(0xCC, "\x00\x11"+note)},
		{"DNL", segmentOf(0xDC, "\x00\x10"+note)},
		{"EXP", segmentOf(0xDF, "\x11"+note)},
		{"DHP", segmentOf(0xDE, "\x08\x00\x10\x00\x10\x01\x01\x11\x00"+note)},
		{"LSE type 2", segmentOf(0xF8, "\x02\x01\x02\x00\x01\x00\x02\x09")},
		{"LSE type 3", segmentOf(0xF8, "\x03\x01\x04\x00\x01\x00\x02\x00\x03\x09")},
		{"LSE type 4", segmentOf(0xF8, "\x04\x00\x01\x00\x02")},
	}
	build := func(segment []byte) *dataset.Dataset {
		ds, _ := noisyJPEGImage(t, 1, 24, 24, losslessJPEG)
		frames := frameBytes(t, ds)
		frames[0] = withSegmentsBeforeScan(t, frames[0], segment, segmentOf(0xFE, hiddenComment))
		setFrames(t, ds, frames)
		return ds
	}
	for _, c := range good {
		ds := build(c.segment)
		if _, err := RemoveJPEGText(ds); err != nil {
			t.Errorf("%s: a well formed segment was refused: %v", c.name, err)
		}
	}
	for _, c := range bad {
		ds := build(c.segment)
		want := frameBytes(t, ds)[0]
		if _, err := RemoveJPEGText(ds); !errors.Is(err, ErrJPEGSegmentOverlong) {
			t.Errorf("%s: %v, want ErrJPEGSegmentOverlong", c.name, err)
		}
		if !bytes.Equal(frameBytes(t, ds)[0], want) {
			t.Errorf("%s: a refused frame was changed", c.name)
		}
	}
}
