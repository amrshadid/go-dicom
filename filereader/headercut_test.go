package filereader_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// TestCutInsideAnElementHeaderIsTruncated: a data set that ends anywhere
// inside the header of an element, after elements that are whole, is cut
// short, whatever byte the cut lands on. The whole elements are kept and
// Truncated says so. Before, a cut 2, 4 or 6 bytes in read as the end of
// the data set, and an odd one failed as a malformed element.
func TestCutInsideAnElementHeaderIsTruncated(t *testing.T) {
	whole := append(explicitElement(0x0008, 0x0060, "CS", []byte("MR")),
		explicitElement(0x0010, 0x0010, "PN", []byte("A^B "))...)
	for _, c := range []struct {
		name, syntax string
		prefix       []byte
		next         []byte
	}{
		// A short VR: tag, VR and a 2-byte length.
		{"explicit short", "1.2.840.10008.1.2.1", whole, explicitElement(0x0010, 0x0020, "LO", []byte("ID"))},
		// A long VR: tag, VR, 2 reserved bytes and a 4-byte length.
		{"explicit long", "1.2.840.10008.1.2.1", whole, explicitElement(0x0010, 0x1002, "SQ", nil)},
		// Implicit VR: tag and a 4-byte length.
		{"implicit", "1.2.840.10008.1.2",
			append(implicitElement(0x0008, 0x0060, []byte("MR")), implicitElement(0x0010, 0x0010, []byte("A^B "))...),
			implicitElement(0x0010, 0x0020, []byte("ID"))},
	} {
		header := 8
		if c.name == "explicit long" {
			header = 12
		}
		for n := 1; n < header; n++ {
			ds := append(append([]byte(nil), c.prefix...), c.next[:n]...)
			df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(buildFile(c.syntax, ds, false))))
			if err != nil {
				t.Errorf("%s, %d bytes in: %v (kind %v)", c.name, n, err, filereader.ErrorKind(err))
				continue
			}
			if !df.Truncated {
				t.Errorf("%s, %d bytes in: Truncated is false", c.name, n)
			}
			if got := len(df.DataElements); got != 2 {
				t.Errorf("%s, %d bytes in: %d elements kept, want the 2 whole ones", c.name, n, got)
			}
		}
	}
}

// TestCutInsideAnItemElementHeaderIsTruncated: the same inside a sequence
// item. The item has undefined length, so nothing but its delimiter says
// where it ends.
func TestCutInsideAnItemElementHeaderIsTruncated(t *testing.T) {
	var ds bytes.Buffer
	ds.Write(explicitElement(0x0008, 0x0060, "CS", []byte("MR")))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x0008))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x1140))
	ds.WriteString("SQ")
	ds.Write([]byte{0, 0})
	_ = binary.Write(&ds, binary.LittleEndian, uint32(0xFFFFFFFF))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xFFFE))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xE000))
	_ = binary.Write(&ds, binary.LittleEndian, uint32(0xFFFFFFFF))
	ds.Write(explicitElement(0x0008, 0x1150, "UI", []byte("1.2.3\x00")))
	next := explicitElement(0x0008, 0x1155, "UI", []byte("1.2.4\x00"))
	for n := 0; n < 8; n++ {
		raw := append(append([]byte(nil), ds.Bytes()...), next[:n]...)
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(buildFile("1.2.840.10008.1.2.1", raw, false))))
		if err != nil {
			t.Errorf("%d bytes in: %v (kind %v)", n, err, filereader.ErrorKind(err))
			continue
		}
		if !df.Truncated {
			t.Errorf("%d bytes in: Truncated is false", n)
		}
	}
}

// TestWholeDataSetIsNotTruncated: the end of the last whole element is the
// end of the data set, not a cut.
func TestWholeDataSetIsNotTruncated(t *testing.T) {
	ds := append(explicitElement(0x0008, 0x0060, "CS", []byte("MR")),
		explicitElement(0x0010, 0x0010, "PN", []byte("A^B "))...)
	df := readFile(t, buildFile("1.2.840.10008.1.2.1", ds, false))
	if df.Truncated || len(df.DataElements) != 2 {
		t.Errorf("Truncated %v with %d elements, want false with 2; warnings %q", df.Truncated, len(df.DataElements), df.Warnings)
	}
}

// TestReadDataElementEndAndCut: element by element, the end of the stream
// before an element is io.EOF, and anywhere inside one an error of kind
// ReadErrorTruncated.
func TestReadDataElementEndAndCut(t *testing.T) {
	elem := explicitElement(0x0010, 0x0020, "LO", []byte("ID"))
	for n := 0; n < len(elem); n++ {
		r := filereader.NewDCMFileReader(filebase.NewFileReader(bytes.NewReader(elem[:n])))
		_, err := r.ReadDataElement(true)
		switch {
		case n == 0 && err != io.EOF:
			t.Errorf("an empty stream gave %v, want io.EOF", err)
		case n > 0 && filereader.ErrorKind(err) != filereader.ReadErrorTruncated:
			t.Errorf("%d bytes in: %v, kind %v, want truncated", n, err, filereader.ErrorKind(err))
		}
	}
}
