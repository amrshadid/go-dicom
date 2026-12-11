package filereader

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
)

// TestEndsInsideAnElementIsSetWithItsWarning holds File.EndsInsideAnElement
// to the reads that warn of a data set ending inside an element, and only
// to those: an element cut short, dropped, and encapsulated Pixel Data with
// no delimiter. A sequence left open at the end is Truncated, its items
// whole, and not this. dscodec refuses a message's data set on the flag,
// so a warning reworded, or a new way to end inside an element that warns
// and does not set it, shows here and not as a data set let through.
func TestEndsInsideAnElementIsSetWithItsWarning(t *testing.T) {
	le := binary.LittleEndian
	element := func(group, elem uint16, vr string, length uint32, value []byte) []byte {
		b := le.AppendUint16(nil, group)
		b = le.AppendUint16(b, elem)
		b = append(b, vr...)
		if vr == "OB" || vr == "SQ" {
			b = append(b, 0, 0)
			b = le.AppendUint32(b, length)
		} else {
			b = le.AppendUint16(b, uint16(length))
		}
		return append(b, value...)
	}
	item := func(value []byte) []byte {
		b := le.AppendUint16(nil, 0xFFFE)
		b = le.AppendUint16(b, 0xE000)
		b = le.AppendUint32(b, uint32(len(value)))
		return append(b, value...)
	}
	modality := element(0x0008, 0x0060, "CS", 2, []byte("CT"))
	const undefined = 0xFFFFFFFF

	for _, c := range []struct {
		name      string
		data      []byte
		syntax    string
		ends      bool
		truncated bool
		warning   string
	}{
		{"a value cut short", append(append([]byte(nil), modality...),
			element(0x0010, 0x0020, "LO", 8, []byte("ID"))...),
			"1.2.840.10008.1.2.1", true, true, "file is truncated"},
		{"encapsulated Pixel Data with no delimiter", append(append([]byte(nil), modality...),
			append(element(0x7FE0, 0x0010, "OB", undefined, nil), append(item(nil), item([]byte{1, 2})...)...)...),
			"1.2.840.10008.1.2.4.50", true, true, "encapsulated pixel data ends with the stream"},
		{"a sequence left open", append(append([]byte(nil), modality...),
			append(element(0x0008, 0x1115, "SQ", undefined, nil), item(element(0x0010, 0x0020, "LO", 2, []byte("ID")))...)...),
			"1.2.840.10008.1.2.1", false, true, ""},
		{"a whole data set", modality, "1.2.840.10008.1.2.1", false, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, err := Read(context.Background(), filebase.NewFileReader(bytes.NewReader(c.data)),
				ReadOptions{TransferSyntaxUID: c.syntax})
			if err != nil {
				t.Fatal(err)
			}
			if f.EndsInsideAnElement != c.ends || f.Truncated != c.truncated {
				t.Errorf("EndsInsideAnElement %v, Truncated %v; want %v, %v\nwarnings: %q",
					f.EndsInsideAnElement, f.Truncated, c.ends, c.truncated, f.Warnings)
			}
			if c.warning == "" {
				return
			}
			warned := false
			for _, w := range f.Warnings {
				warned = warned || strings.Contains(w, c.warning)
			}
			if !warned {
				t.Errorf("no warning says %q: %q", c.warning, f.Warnings)
			}
		})
	}
}
