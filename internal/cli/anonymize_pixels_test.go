package cli

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// The command exists to produce files that can leave the building, and it
// wrote an ultrasound with the patient's name drawn across it as readily as
// anything else (#233).

// writeDrawnOnInstance writes a 4 by 4, 8-bit image of the given modality,
// every sample 200. Its SOP class is the ultrasound class for US and CT
// Image Storage for any other modality: the SOP class is part of what says an
// image is drawn on, so a CT must not carry an ultrasound's.
func writeDrawnOnInstance(t *testing.T, path, modality string) {
	t.Helper()
	sopClass := "1.2.840.10008.5.1.4.1.1.2"
	if modality == "US" {
		sopClass = "1.2.840.10008.5.1.4.1.1.6.1"
	}
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	add := func(tg tag.Tag, vr dataelem.VR, value interface{}) {
		if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	us := func(v uint16) []byte {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, v)
		return b
	}
	add(tagSOPClassUID, dataelem.UI, sopClass)
	add(tagSOPInstanceUID, dataelem.UI, "1.2.826.0.1.3680043.10.511.9.7")
	add(tag.New(0x0008, 0x0060), dataelem.CS, modality)
	add(tagPatientName, dataelem.PN, "Doe^John")
	add(tagStudyUID, dataelem.UI, testStudyUID)
	add(tag.New(0x0028, 0x0002), dataelem.US, us(1))
	add(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
	add(tag.New(0x0028, 0x0010), dataelem.US, us(4))
	add(tag.New(0x0028, 0x0011), dataelem.US, us(4))
	add(tag.New(0x0028, 0x0100), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0101), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0102), dataelem.US, us(7))
	add(tag.New(0x0028, 0x0103), dataelem.US, us(0))
	px := make([]byte, 16)
	for i := range px {
		px[i] = 200
	}
	add(tag.New(0x7FE0, 0x0010), dataelem.OB, px)
	if err := writeDICOMFile(path, sopClass, "1.2.826.0.1.3680043.10.511.9.7", ds); err != nil {
		t.Fatal(err)
	}
}

// TestAnonymizeRefusesAnImageThatMayBeDrawnOn: without being told where the
// text is, or that there is none, an image of a kind that is drawn on is not
// written at all.
func TestAnonymizeRefusesAnImageThatMayBeDrawnOn(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "us.dcm"), filepath.Join(dir, "out.dcm")
	writeDrawnOnInstance(t, in, "US")

	err := runAnonymize(in, out)
	if err == nil {
		t.Fatal("an ultrasound was written with its pixels unexamined")
	}
	for _, want := range []string{"-redact", "-allow-burned-in", "US"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not mention %s", err, want)
		}
	}
	if _, statErr := filepath.Glob(out); statErr != nil {
		t.Fatal(statErr)
	}
	if matches, _ := filepath.Glob(out); len(matches) != 0 {
		t.Error("the refused file was written")
	}

	// The caller's word that it is clean is enough.
	if err := runAnonymize("-allow-burned-in", in, out); err != nil {
		t.Fatalf("-allow-burned-in: %v", err)
	}
	_, ds := readAnonymized(t, out)
	if px := pixelsOf(t, ds); px[0] != 200 {
		t.Error("-allow-burned-in changed the pixels")
	}

	// A CT is not a kind that is drawn on, and needs neither.
	ct := filepath.Join(dir, "ct.dcm")
	writeDrawnOnInstance(t, ct, "CT")
	if err := runAnonymize(ct, filepath.Join(dir, "ct-out.dcm")); err != nil {
		t.Errorf("a CT was refused: %v", err)
	}
}

// TestAnonymizeRedacts: the regions are black in the file written, the rest
// of the image is as it was, and the file says its pixels were cleaned.
func TestAnonymizeRedacts(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "us.dcm"), filepath.Join(dir, "out.dcm")
	writeDrawnOnInstance(t, in, "US")

	if err := runAnonymize("-redact", "0,0,4,1", "-redact", "3,3,1,1", in, out); err != nil {
		t.Fatalf("anonymize -redact: %v", err)
	}
	_, ds := readAnonymized(t, out)
	px := pixelsOf(t, ds)
	for i, v := range px {
		want := byte(200)
		if i < 4 || i == 15 {
			want = 0
		}
		if v != want {
			t.Errorf("pixel %d is %d, want %d", i, v, want)
		}
	}
	if got := text(ds, tag.New(0x0028, 0x0301)); got != "NO" {
		t.Errorf("Burned In Annotation is %q, want NO", got)
	}
	if got := text(ds, tagIdentityGone); got != "YES" {
		t.Errorf("Patient Identity Removed is %q", got)
	}

	for _, bad := range []string{"1,2,3", "a,b,c,d", "0,0,0,5", "0,0,4,-1", ""} {
		if err := runAnonymize("-redact", bad, in, filepath.Join(dir, "bad.dcm")); err == nil {
			t.Errorf("-redact %q was accepted", bad)
		}
	}
	// A region that misses the image fails the file; nothing is written.
	missed := filepath.Join(dir, "missed.dcm")
	if err := runAnonymize("-redact", "10,10,2,2", in, missed); err == nil {
		t.Error("a region outside the image was accepted")
	}
	if matches, _ := filepath.Glob(missed); len(matches) != 0 {
		t.Error("a file whose region missed was written")
	}
}

func pixelsOf(t *testing.T, ds *dataset.Dataset) []byte {
	t.Helper()
	elem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		t.Fatal("the output has no Pixel Data")
	}
	raw, _ := elem.GetValue().([]byte)
	if len(raw) < 16 {
		t.Fatalf("Pixel Data is %d bytes", len(raw))
	}
	return raw
}

// TestAnonymizeRedactsACompressedImage: the images that carry burned-in text
// are mostly stored compressed, and -redact refused them (#240). The output
// keeps RLE Lossless, the region is black, and every other pixel is what the
// compressed image decodes to.
func TestAnonymizeRedactsACompressedImage(t *testing.T) {
	corpus := outsidetools.PydicomDataDir()
	if corpus == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	in := filepath.Join(corpus, "SC_rgb_rle.dcm")
	if _, err := os.Stat(in); err != nil {
		t.Skipf("SC_rgb_rle.dcm is not present: %v", err)
	}
	out := filepath.Join(t.TempDir(), "out.dcm")
	if err := runAnonymize("-redact", "0,0,100,10", in, out); err != nil {
		t.Fatalf("anonymize -redact: %v", err)
	}

	_, source := readAnonymized(t, in)
	meta, ds := readAnonymized(t, out)
	if meta.TransferSyntaxUID != "1.2.840.10008.1.2.5" {
		t.Errorf("transfer syntax %q, want RLE Lossless", meta.TransferSyntaxUID)
	}
	want, err := source.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	// 100 by 100 RGB: the first ten rows are the region.
	region := 10 * 100 * 3
	if len(got) < len(want) {
		t.Fatalf("Pixel Data is %d bytes, the image %d", len(got), len(want))
	}
	for i := 0; i < region; i++ {
		if got[i] != 0 {
			t.Fatalf("byte %d of the region is %d", i, got[i])
		}
	}
	if !bytes.Equal(got[region:len(want)], want[region:]) {
		t.Error("pixels outside the region differ from the decoded source")
	}
}

// writeCodedInstance writes a 64 by 48 8-bit ultrasound of a gradient,
// coded in syntax (lossy JPEG at quality 90), and returns the samples it
// decodes to.
func writeCodedInstance(t *testing.T, path, syntax string) []byte {
	t.Helper()
	const w, h = 64, 48
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	add := func(tg tag.Tag, vr dataelem.VR, value interface{}) {
		if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	us := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
	sopClass, instance := "1.2.840.10008.5.1.4.1.1.6.1", "1.2.826.0.1.3680043.10.511.9.8"
	add(tagSOPClassUID, dataelem.UI, sopClass)
	add(tagSOPInstanceUID, dataelem.UI, instance)
	add(tag.New(0x0008, 0x0060), dataelem.CS, "US")
	add(tagPatientName, dataelem.PN, "Doe^John")
	add(tagStudyUID, dataelem.UI, testStudyUID)
	add(tag.New(0x0028, 0x0002), dataelem.US, us(1))
	add(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
	add(tag.New(0x0028, 0x0010), dataelem.US, us(h))
	add(tag.New(0x0028, 0x0011), dataelem.US, us(w))
	add(tag.New(0x0028, 0x0100), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0101), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0102), dataelem.US, us(7))
	add(tag.New(0x0028, 0x0103), dataelem.US, us(0))
	px := make([]byte, w*h)
	for i := range px {
		px[i] = byte(40 + i%w*2 + i/w)
	}
	add(tag.New(0x7FE0, 0x0010), dataelem.OB, px)
	encoder, ok := dataset.PixelEncoderFor(syntax)
	if !ok {
		t.Fatalf("no coder for %s", syntax)
	}
	if err := encoder.EncodeInPlace(ds, dataset.EncoderParams{JPEGQuality: 90}); err != nil {
		t.Fatalf("%s: %v", syntax, err)
	}
	decoded, err := ds.Clone().DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDICOMFile(path, sopClass, instance, ds); err != nil {
		t.Fatal(err)
	}
	return decoded
}

// TestAnonymizeRedactKeepsALosslessSyntax: -redact keeps a lossless syntax,
// each frame decoded, filled and coded again in it, whether the pixels are
// read with the file (as a file is that cannot be read the other way) or
// left in it and coded as the output is written, and the two outputs are the
// same bytes. A lossy syntax is decoded and written native, both ways.
func TestAnonymizeRedactKeepsALosslessSyntax(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		syntax, want string
	}{
		{"1.2.840.10008.1.2.5", "1.2.840.10008.1.2.5"},       // RLE Lossless
		{"1.2.840.10008.1.2.4.80", "1.2.840.10008.1.2.4.80"}, // JPEG-LS Lossless
		{"1.2.840.10008.1.2.4.90", "1.2.840.10008.1.2.4.90"}, // JPEG 2000 Lossless
		{"1.2.840.10008.1.2.8.1", "1.2.840.10008.1.2.8.1"},   // Deflated Image Frame Compression
		{"1.2.840.10008.1.2.4.50", "1.2.840.10008.1.2.1"},    // JPEG Baseline, lossy: native
	} {
		in := filepath.Join(dir, "in.dcm")
		source := writeCodedInstance(t, in, c.syntax)
		var outputs [][]byte
		// One anonymizer, so that both outputs get the same new UIDs.
		anonymizer := anonymize.NewAnonymizer(anonymize.BasicProfile)
		for _, read := range []anonymizeRead{{threshold: leftInFileAbove}, {whole: true}} {
			out := filepath.Join(dir, "out.dcm")
			_ = os.Remove(out)
			ac := &AnonymizeCommand{redact: redaction{regions: []dataset.PixelRegion{{X: 0, Y: 0, Width: 20, Height: 10}}}}
			if err := ac.anonymizeFileAs(anonymizer, in, out, read); err != nil {
				t.Fatalf("%s, read whole %v: %v", c.syntax, read.whole, err)
			}
			meta, ds := readAnonymized(t, out)
			if meta.TransferSyntaxUID != c.want {
				t.Errorf("%s, read whole %v: written in %s, want %s", c.syntax, read.whole, meta.TransferSyntaxUID, c.want)
			}
			got, err := ds.DecodedPixelData()
			if err != nil {
				t.Fatalf("%s: %v", c.syntax, err)
			}
			for i, v := range got {
				want := source[i]
				if i%64 < 20 && i/64 < 10 {
					want = 0
				}
				if v != want {
					t.Fatalf("%s, read whole %v: sample %d is %d, want %d", c.syntax, read.whole, i, v, want)
				}
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			outputs = append(outputs, data)
		}
		if where := differenceOutsidePatientID(t, outputs[1], outputs[0]); where >= 0 {
			t.Errorf("%s: the outputs read whole and left in the file differ at %d", c.syntax, where)
		}
	}
}
