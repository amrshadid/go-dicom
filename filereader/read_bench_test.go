package filereader

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
)

// BenchmarkReadCTSmall reads pydicom's CT_small.dcm from memory, the read the
// context checks must not slow (one look at the context per 256 elements and
// per megabyte copied).
func BenchmarkReadCTSmall(b *testing.B) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		b.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	data, err := os.ReadFile(filepath.Join(dir, "CT_small.dcm"))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data))); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkReadManyElements reads a data set of 20000 short elements, where
// a per-element cost would show.
func BenchmarkReadManyElements(b *testing.B) {
	data := manyElementsFile(20000)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data))); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkReadLargeValue reads a file whose Pixel Data is 64 MiB, where a
// per-byte cost would show.
func BenchmarkReadLargeValue(b *testing.B) {
	data := largeValueFile(64 << 20)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data))); err != nil {
			b.Fatal(err)
		}
	}
}

// explicitLEHeader is a preamble, DICM and a file meta group declaring
// Explicit VR Little Endian.
func explicitLEHeader() []byte {
	var buf bytes.Buffer
	buf.Write(make([]byte, 128))
	buf.WriteString("DICM")
	syntax := []byte("1.2.840.10008.1.2.1\x00")
	elem := func(group, element uint16, vr string, value []byte) []byte {
		var e bytes.Buffer
		_ = binary.Write(&e, binary.LittleEndian, group)
		_ = binary.Write(&e, binary.LittleEndian, element)
		e.WriteString(vr)
		_ = binary.Write(&e, binary.LittleEndian, uint16(len(value)))
		e.Write(value)
		return e.Bytes()
	}
	body := elem(0x0002, 0x0010, "UI", syntax)
	buf.Write(elem(0x0002, 0x0000, "UL", binary.LittleEndian.AppendUint32(nil, uint32(len(body)))))
	buf.Write(body)
	return buf.Bytes()
}

// manyElementsFile is a file of n private LO elements of 8 bytes each, in
// tag order: (0009,0010) a creator, then (0009,1000)... in groups as needed.
func manyElementsFile(n int) []byte {
	buf := bytes.NewBuffer(explicitLEHeader())
	for i := 0; i < n; i++ {
		group := uint16(0x0011 + 2*(i/0xF000))
		element := uint16(0x1000 + i%0xF000)
		_ = binary.Write(buf, binary.LittleEndian, group)
		_ = binary.Write(buf, binary.LittleEndian, element)
		buf.WriteString("LO")
		_ = binary.Write(buf, binary.LittleEndian, uint16(8))
		buf.WriteString("VALUE123")
	}
	return buf.Bytes()
}

// largeValueHeader is the header of a file whose only data element is
// Pixel Data, OB, of n bytes; the value follows it.
func largeValueHeader(n uint32) []byte {
	buf := bytes.NewBuffer(explicitLEHeader())
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x7FE0))
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x0010))
	buf.WriteString("OB")
	buf.Write([]byte{0, 0})
	_ = binary.Write(buf, binary.LittleEndian, n)
	return buf.Bytes()
}

// largeValueFile is largeValueHeader and its n zero bytes.
func largeValueFile(n uint32) []byte {
	return append(largeValueHeader(n), make([]byte, n)...)
}
