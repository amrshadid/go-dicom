package filewriter_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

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
