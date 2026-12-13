package filereader_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"runtime"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// liveHeap is the heap in use after a collection.
func liveHeap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// TestMaxHeaderBytesBoundsWhatIsHeld: with SkipBulkData, memory after the
// read and GetDataset stays within about MaxHeaderBytes, for elements and
// for empty items alike, and a file past it is refused. The count was a
// quarter to a tenth of the memory: 1.5 million empty items, 12 MB of file,
// held 450 MB under a bound of 64 MiB.
func TestMaxHeaderBytesBoundsWhatIsHeld(t *testing.T) {
	if testing.Short() {
		t.Skip("reads files of hundreds of thousands of elements")
	}
	const bound = 16 << 20
	head := buildFile("1.2.840.10008.1.2.1", nil, false)
	items := func(n int) []byte {
		var b bytes.Buffer
		b.Write([]byte{0x08, 0x00, 0x15, 0x11, 'S', 'Q', 0, 0, 0xFF, 0xFF, 0xFF, 0xFF})
		for i := 0; i < n; i++ {
			b.Write([]byte{0xFE, 0xFF, 0x00, 0xE0, 0, 0, 0, 0})
		}
		b.Write([]byte{0xFE, 0xFF, 0xDD, 0xE0, 0, 0, 0, 0})
		return b.Bytes()
	}
	elements := func(n int) []byte {
		var b bytes.Buffer
		for i := 0; i < n; i++ {
			_ = binary.Write(&b, binary.LittleEndian, [2]uint16{uint16(0x0011 + 2*(i/0xEFFF)), uint16(0x1000 + i%0xEFFF)})
			b.Write([]byte{'U', 'S', 2, 0, 1, 0})
		}
		return b.Bytes()
	}
	read := func(body []byte) (uint64, error) {
		raw := append(append([]byte{}, head...), body...)
		base := liveHeap()
		df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(raw)),
			filereader.ReadOptions{SkipBulkData: true, MaxHeaderBytes: bound})
		if err != nil {
			return 0, err
		}
		ds := df.GetDataset()
		held := liveHeap() - base
		runtime.KeepAlive(df)
		runtime.KeepAlive(ds)
		return held, nil
	}
	for name, body := range map[string][]byte{
		"empty items": items(bound / filereader.ItemCost * 9 / 10),
		"elements":    elements(bound / filereader.ElementCost * 9 / 10),
	} {
		held, err := read(body)
		if err != nil {
			t.Fatalf("%s within the bound: %v", name, err)
		}
		if held > bound*5/4 {
			t.Errorf("%s within a bound of %d MiB held %d MiB", name, bound>>20, held>>20)
		}
	}
	for name, body := range map[string][]byte{
		"empty items": items(bound / filereader.ItemCost * 2),
		"elements":    elements(bound / filereader.ElementCost * 2),
	} {
		if _, err := read(body); !errors.Is(err, filereader.ErrHeaderTooLarge) {
			t.Errorf("%s past the bound: %v, want ErrHeaderTooLarge", name, err)
		}
	}
}
