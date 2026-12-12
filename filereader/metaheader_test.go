package filereader

import (
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// bigEndianName is Patient's Name "Doe " in Explicit VR Big Endian, and
// bigEndianRows Rows 512: read as little endian the name's tag is (1000,1000)
// and Rows is 2 rather than 512.
var (
	bigEndianName = []byte{0x00, 0x10, 0x00, 0x10, 'P', 'N', 0, 4, 'D', 'o', 'e', ' '}
	bigEndianRows = []byte{0x00, 0x28, 0x00, 0x10, 'U', 'S', 0, 2, 0x02, 0x00}
)

func checkBigEndianRead(t *testing.T, df *DICOMFile) {
	t.Helper()
	if got := df.FileMetaInfo.TransferSyntaxUID; got != "1.2.840.10008.1.2.2" {
		t.Errorf("Transfer Syntax UID %q, want 1.2.840.10008.1.2.2", got)
	}
	ds := df.GetDataset()
	if name := ds.TextOrEmpty(tag.New(0x0010, 0x0010)); name != "Doe" {
		t.Errorf("Patient's Name %q, want Doe", name)
	}
	if rows, ok := ds.Uint(tag.New(0x0028, 0x0010)); !ok || rows != 512 {
		t.Errorf("Rows %d %v, want 512", rows, ok)
	}
}

// A Transfer Syntax UID padded with a space, which PS3.5 6.2 pads with a
// NUL, names its syntax all the same: the big endian data set was read as
// little endian and lost, with no error. pydicom and dcmdump read it.
func TestATransferSyntaxPaddedWithASpaceIsRead(t *testing.T) {
	data := metaFile([][2]string{{"0010", "1.2.840.10008.1.2.2 "}}, append(append([]byte{}, bigEndianName...), bigEndianRows...))
	checkBigEndianRead(t, readBytes(t, data))
}

// A File Meta Information Group Length too small for its group does not
// end the header early: the rest of group 0002, the Transfer Syntax UID in
// it, was read into the data set, and the big endian data set was lost.
func TestAMetaGroupLengthTooSmallLeavesNoMetaInTheDataSet(t *testing.T) {
	data := metaFile([][2]string{{"0002", "1.2.840.10008.5.1.4.1.1.7"}, {"0010", "1.2.840.10008.1.2.2"}},
		append(append([]byte{}, bigEndianName...), bigEndianRows...))
	// The length covers the first element only.
	binary.LittleEndian.PutUint32(data[128+4+8:], 8+26)
	df := readBytes(t, data)
	checkBigEndianRead(t, df)
	for _, tg := range df.GetDataset().Tags() {
		if tg.Group() == 0x0002 {
			t.Errorf("%s is in the data set", tg)
		}
	}
}
