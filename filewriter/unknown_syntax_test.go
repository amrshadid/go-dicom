package filewriter_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// TestAnUnknownSyntaxIsWrittenInTheEncodingItWasRead: a file whose meta names
// a transfer syntax the writer does not know, "000000000000" (not a UID) or
// a private one, is read in the encoding the reader finds in its data set.
// It is written back in that encoding, in preserve and normalized writes,
// so the file written reads back as the same data set. The writer used to
// fall back to Implicit VR Little Endian for what is not a UID, under
// Explicit VR elements kept as read, and the second read failed inside the
// sequence: a fuzzer found the file.
func TestAnUnknownSyntaxIsWrittenInTheEncodingItWasRead(t *testing.T) {
	body := func(vr func(string) string) []byte {
		return bytes.Join([][]byte{
			element(0x0008, 0x0016, vr("UI"), []byte("1.3.6.1.4.1.99999.1.1\x00")),
			element(0x0008, 0x0018, vr("UI"), []byte("1.2.3.4\x00")),
			delimited(0x0008, 0x2218, vr("SQ"), item(true, element(0x0008, 0x0100, vr("SH"), []byte("T-D1100 ")))),
			element(0x0010, 0x0010, vr("PN"), []byte("Doe^John")),
		}, nil)
	}
	encodings := map[string][]byte{
		"explicit": body(func(v string) string { return v }),
		"implicit": body(func(string) string { return "" }),
	}
	for _, syntax := range []string{"000000000000", "1.2.3.4.5.99"} {
		for encoding, dataSet := range encodings {
			df := readPart10(t, part10(t, syntax, dataSet))
			if df.ExplicitVR != (encoding == "explicit") {
				t.Fatalf("%s %s: the reader found explicit VR %v", syntax, encoding, df.ExplicitVR)
			}
			for name, opts := range map[string]filewriter.WriteOptions{"preserve": {Preserve: true}, "normalized": {}} {
				t.Run(syntax+"/"+encoding+"/"+name, func(t *testing.T) {
					var out bytes.Buffer
					if err := filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(df), df.GetDataset(), opts); err != nil {
						t.Fatal(err)
					}
					back, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
					if err != nil {
						t.Fatalf("the file written cannot be read: %v", err)
					}
					if back.ExplicitVR != df.ExplicitVR || back.IsLittleEndian != df.IsLittleEndian {
						t.Errorf("written explicit VR %v little endian %v, read as %v %v",
							back.ExplicitVR, back.IsLittleEndian, df.ExplicitVR, df.IsLittleEndian)
					}
					for _, d := range dataset.Diff(df.GetDataset(), back.GetDataset(), dataset.DiffOptions{IgnoreGroups: []uint16{0x0002}}) {
						t.Errorf("%s %s differs: %s", d.Kind, d.Path, d.Detail)
					}
				})
			}
		}
	}
}

// TestNativePixelDataUnderAnUnknownSyntaxIsWrittenNative: a file that names a
// transfer syntax PS3.6 does not define, over Pixel Data that is a plain value,
// is written with the Pixel Data as it was read. The writer takes an unknown
// syntax to encapsulate Pixel Data, as a private compressed syntax does, and
// wrapped the plain bytes in an undefined length value that no reader could
// read back: a fuzzer found the file.
func TestNativePixelDataUnderAnUnknownSyntaxIsWrittenNative(t *testing.T) {
	samples := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	source := part10(t, "1.2.3.4.5.99", element(0x7FE0, 0x0010, "OW", samples))
	df := readPart10(t, source)

	for name, opts := range map[string]filewriter.WriteOptions{"preserve": {Preserve: true}, "normalized": {}} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(df), df.GetDataset(), opts); err != nil {
				t.Fatal(err)
			}
			back, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
			if err != nil {
				t.Fatalf("the file written cannot be read: %v", err)
			}
			elem, ok := back.GetDataset().Get(tag.New(0x7FE0, 0x0010))
			if !ok {
				t.Fatal("Pixel Data was lost")
			}
			if got, _ := elem.Bytes(); !bytes.Equal(got, samples) {
				t.Errorf("Pixel Data is % x, want % x", got, samples)
			}
		})
	}
}
