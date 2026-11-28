package filereader_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filereader/attributes"
)

// manyItems is a data set whose one sequence has n items, each holding one
// short text element, and an element after it.
func manyItems(n int) []byte {
	var ds bytes.Buffer
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x0008))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x1140))
	ds.WriteString("SQ")
	ds.Write([]byte{0, 0})
	_ = binary.Write(&ds, binary.LittleEndian, uint32(0xFFFFFFFF))
	for i := 0; i < n; i++ {
		element := explicitElement(0x0008, 0x1150, "UI", []byte("1.2.3.4\x00"))
		_ = binary.Write(&ds, binary.LittleEndian, uint16(0xFFFE))
		_ = binary.Write(&ds, binary.LittleEndian, uint16(0xE000))
		_ = binary.Write(&ds, binary.LittleEndian, uint32(len(element)))
		ds.Write(element)
	}
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xFFFE))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xE0DD))
	_ = binary.Write(&ds, binary.LittleEndian, uint32(0))
	ds.Write(explicitElement(0x0010, 0x0020, "LO", []byte("ID123 ")))
	return buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false)
}

func readWith(raw []byte, options filereader.ReadOptions) (*filereader.DICOMFile, error) {
	return filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(raw)), options)
}

// TestMaxHeaderBytesBoundsTheWholeTree: MaxValueLength bounds each value, and
// a sequence of a hundred thousand items each within it still filled memory.
// MaxHeaderBytes counts what the tree holds, exactly as the constants say, so
// a limit one byte short of a file's cost refuses it and the cost itself
// reads it, whatever the file's size; the refusal is typed, and says where it
// stopped and nothing of the file.
func TestMaxHeaderBytesBoundsTheWholeTree(t *testing.T) {
	const items = 100_000
	raw := manyItems(items)

	// What the file costs: the sequence's element, each item with its element
	// and the 8 bytes of value, and the element after the sequence. The meta
	// group is not counted.
	cost := int64(filereader.ElementCost) + // the sequence
		int64(items)*(filereader.ItemCost+filereader.ElementCost+8) +
		filereader.ElementCost + 6 // Patient ID

	df, err := readWith(raw, filereader.ReadOptions{MaxHeaderBytes: cost})
	if err != nil {
		t.Fatalf("a limit equal to the file's cost refused it: %v", err)
	}
	if len(df.DataElements) != 2 {
		t.Errorf("read %d elements, want the sequence and the one after it", len(df.DataElements))
	}

	_, err = readWith(raw, filereader.ReadOptions{MaxHeaderBytes: cost - 1})
	var tooLarge *filereader.HeaderTooLargeError
	if !errors.Is(err, filereader.ErrHeaderTooLarge) || !errors.As(err, &tooLarge) {
		t.Fatalf("a limit one byte short: %v, want ErrHeaderTooLarge", err)
	}
	if tooLarge.Max != cost-1 || tooLarge.Offset <= 0 {
		t.Errorf("the error says %+v", tooLarge)
	}
	// The same through the attributes reader.
	if _, err := attributes.Read(filebase.NewFileReader(bytes.NewReader(raw)),
		attributes.ReadOptions{MaxHeaderBytes: 1 << 10}); !errors.Is(err, attributes.ErrHeaderTooLarge) {
		t.Errorf("attributes.Read with a small limit: %v", err)
	}

	// No limit is as it was.
	if _, err := readWith(raw, filereader.ReadOptions{}); err != nil {
		t.Errorf("no limit: %v", err)
	}
}

// TestMaxHeaderBytesCountsValuesHeldNotValuesSkipped: a long value is held
// and counted, and left in the file it costs only its element.
func TestMaxHeaderBytesCountsValuesHeldNotValuesSkipped(t *testing.T) {
	var ds bytes.Buffer
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x7FE0))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x0010))
	ds.WriteString("OB")
	ds.Write([]byte{0, 0})
	_ = binary.Write(&ds, binary.LittleEndian, uint32(100_000))
	ds.Write(make([]byte, 100_000))
	raw := buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false)

	if _, err := readWith(raw, filereader.ReadOptions{MaxHeaderBytes: 50_000}); !errors.Is(err, filereader.ErrHeaderTooLarge) {
		t.Errorf("a value of 100000 bytes held under a limit of 50000: %v", err)
	}
	if _, err := readWith(raw, filereader.ReadOptions{MaxHeaderBytes: 50_000, SkipBulkData: true}); err != nil {
		t.Errorf("the same left in the file: %v", err)
	}
}
