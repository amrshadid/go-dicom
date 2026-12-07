package filewriter_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// fragments is encapsulated Pixel Data's value as a reader holds it: an
// empty Basic Offset Table and one fragment (PS3.5 A.4), without the
// delimiter that closes them.
func fragments(frame []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint16{0xFFFE, 0xE000})
	_ = binary.Write(&b, binary.LittleEndian, uint32(0))
	_ = binary.Write(&b, binary.LittleEndian, []uint16{0xFFFE, 0xE000})
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(frame)))
	b.Write(frame)
	return b.Bytes()
}

// jpegFileWithIcon is a JPEG Baseline file whose Icon Image Sequence item
// holds encapsulated Pixel Data, as the image's does (PS3.5 A.4, PS3.3 F.7).
func jpegFileWithIcon(t testing.TB, icon, image []byte) []byte {
	return fileWithIcon(t, "1.2.840.10008.1.2.4.50", icon, image)
}

// fileWithIcon is jpegFileWithIcon under syntax.
func fileWithIcon(t testing.TB, syntax string, icon, image []byte) []byte {
	t.Helper()
	us := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
	pixelModule := func() [][]byte {
		return [][]byte{
			element(0x0028, 0x0002, "US", us(1)),
			element(0x0028, 0x0004, "CS", []byte("MONOCHROME2 ")),
			element(0x0028, 0x0010, "US", us(2)),
			element(0x0028, 0x0011, "US", us(2)),
			element(0x0028, 0x0100, "US", us(8)),
			element(0x0028, 0x0101, "US", us(8)),
			element(0x0028, 0x0102, "US", us(7)),
			element(0x0028, 0x0103, "US", us(0)),
		}
	}
	iconItem := append(pixelModule(), delimited(0x7FE0, 0x0010, "OB", fragments(icon)))
	ds := [][]byte{
		element(0x0008, 0x0016, "UI", []byte("1.2.840.10008.5.1.4.1.1.7\x00")),
		element(0x0008, 0x0018, "UI", []byte("1.2.3.4\x00")),
	}
	ds = append(ds, pixelModule()...)
	ds = append(ds,
		delimited(0x0088, 0x0200, "SQ", item(true, iconItem...)),
		delimited(0x7FE0, 0x0010, "OB", fragments(image)),
	)
	return part10(t, syntax, bytes.Join(ds, nil))
}

// TestAnIconsEncapsulatedPixelDataIsWrittenEncapsulated: Pixel Data inside
// an Icon Image Sequence item of a JPEG file is fragments, and is written as
// fragments, with undefined length and a closing delimiter, in a plain write
// and in a preserved one. It was written as a defined length OB of the
// fragments' bytes, which dcmdump shows as "OB fe\ff\00\e0...", because the
// writer of an item did not know that the syntax encapsulates Pixel Data.
func TestAnIconsEncapsulatedPixelDataIsWrittenEncapsulated(t *testing.T) {
	icon, image := []byte{0xFF, 0xD8, 0xFF, 0xD9}, []byte{0xFF, 0xD8, 0x00, 0x01, 0xFF, 0xD9}
	source := jpegFileWithIcon(t, icon, image)
	df := readPart10(t, source)

	for name, opts := range map[string]filewriter.WriteOptions{"preserve": {Preserve: true}, "plain": {}} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(df), df.GetDataset(), opts); err != nil {
				t.Fatal(err)
			}
			if name == "preserve" && !bytes.Equal(out.Bytes(), source) {
				t.Errorf("preserve wrote %d bytes that differ from the %d read, first at %d",
					out.Len(), len(source), firstDifference(out.Bytes(), source))
			}
			back, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
			if err != nil {
				t.Fatalf("the file written cannot be read: %v", err)
			}
			seq, err := back.GetDataset().GetSequence(tag.New(0x0088, 0x0200))
			if err != nil || seq.Length() != 1 {
				t.Fatalf("Icon Image Sequence: %v", err)
			}
			first, _ := seq.Get(0)
			elem, ok := first.(*dataset.Dataset).Get(tag.New(0x7FE0, 0x0010))
			if !ok {
				t.Fatal("the icon's Pixel Data was lost")
			}
			if _, _, undefined, _ := elem.Original(); !undefined {
				t.Error("the icon's Pixel Data was written with a defined length")
			}
			if got, _ := elem.Bytes(); !bytes.Equal(got, fragments(icon)) {
				t.Errorf("the icon's Pixel Data is % x, want % x", got, fragments(icon))
			}
		})
	}
}

// TestPreserveKeepsDelimitedFragmentsUnderANativeSyntax: Pixel Data a file
// closed with a delimiter under a syntax that does not encapsulate, which is
// not conformant but is read, is kept delimited by a preserved write, in an
// item and at the top level: the file is written as it was read.
func TestPreserveKeepsDelimitedFragmentsUnderANativeSyntax(t *testing.T) {
	source := fileWithIcon(t, "1.2.840.10008.1.2.1", []byte{1, 2, 3, 4}, []byte{5, 6, 7, 8})
	df := readPart10(t, source)
	got := writePreserved(t, df, df.GetDataset(), filewriter.WriteOptions{})
	if !bytes.Equal(got, source) {
		t.Fatalf("preserve wrote %d bytes that differ from the %d read, first at %d",
			len(got), len(source), firstDifference(got, source))
	}
}
