package overlays_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/overlays"
	"github.com/amrshadid/go-dicom/tag"
)

func addAll(t *testing.T, ds *dataset.Dataset, elements ...*dataelem.DataElement) {
	t.Helper()
	for _, e := range elements {
		ds.Remove(e.GetTag().(tag.Tag))
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
}

// TestFromDataset: the overlay groups of a data set become OverlayGroups
// with their own group numbers, origin and frames, a multi-frame overlay's
// data as stored, and an embedded overlay unpacked into 1-bit planes, one
// for each image frame.
func TestFromDataset(t *testing.T) {
	const rows, columns = 3, 5
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	px := make([]byte, 0, 2*2*rows*columns)
	var embedded [][]uint8
	for f := 0; f < 2; f++ {
		plane := make([]uint8, rows*columns)
		for i := range plane {
			v := uint16(i * 100)
			if (i+f)%4 == 0 {
				v |= 1 << 13
				plane[i] = 1
			}
			px = binary.LittleEndian.AppendUint16(px, v)
		}
		embedded = append(embedded, plane)
	}
	multi := [][]uint8{{1, 0, 0, 1}, {0, 1, 1, 0}}
	data := dataset.PackBits(multi, 2, 2)
	data = append(data, 0)
	origin := binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, 2), 3)
	addAll(t, ds,
		dataelem.NewDataElement(tag.New(0x0028, 0x0002), dataelem.US, uint16(1)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"),
		dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "2"),
		dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, uint16(rows)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0011), dataelem.US, uint16(columns)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, uint16(16)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0101), dataelem.US, uint16(12)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, uint16(11)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0103), dataelem.US, uint16(0)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0010), dataelem.US, uint16(2)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0011), dataelem.US, uint16(2)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0015), dataelem.IS, "2"),
		dataelem.NewDataElement(tag.New(0x6000, 0x0040), dataelem.CS, "R"),
		dataelem.NewDataElement(tag.New(0x6000, 0x0050), dataelem.SS, origin),
		dataelem.NewDataElement(tag.New(0x6000, 0x0051), dataelem.US, uint16(1)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0100), dataelem.US, uint16(1)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0102), dataelem.US, uint16(0)),
		dataelem.NewDataElement(tag.New(0x6000, 0x1500), dataelem.LO, "RING"),
		dataelem.NewDataElement(tag.New(0x6000, 0x3000), dataelem.OW, data),
		dataelem.NewDataElement(tag.New(0x6004, 0x0010), dataelem.US, uint16(rows)),
		dataelem.NewDataElement(tag.New(0x6004, 0x0011), dataelem.US, uint16(columns)),
		dataelem.NewDataElement(tag.New(0x6004, 0x0040), dataelem.CS, "G"),
		dataelem.NewDataElement(tag.New(0x6004, 0x0100), dataelem.US, uint16(16)),
		dataelem.NewDataElement(tag.New(0x6004, 0x0102), dataelem.US, uint16(13)),
		dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW, px),
	)
	om, err := overlays.FromDataset(ds)
	if err != nil {
		t.Fatal(err)
	}
	if om.GetOverlayCount() != 2 {
		t.Fatalf("%d overlays, want 2", om.GetOverlayCount())
	}
	ring, ok := om.GetOverlay(0x6000)
	if !ok || ring.OverlayType != "R" || ring.OverlayLabel != "RING" || ring.OriginRow != 2 || ring.OriginColumn != 3 ||
		ring.Frames != 2 || ring.FirstFrame != 1 || !bytes.Equal(ring.OverlayData, dataset.PackBits(multi, 2, 2)) {
		t.Errorf("6000 is %+v", ring)
	}
	plane, err := om.ExtractBitPlane(0x6000, 0)
	if err != nil || !plane[0][0] || plane[0][1] || plane[1][0] || !plane[1][1] {
		t.Errorf("6000's first plane is %v (%v)", plane, err)
	}
	bit, ok := om.GetOverlay(0x6004)
	if !ok || bit.OverlayBitsAllocated != 1 || bit.OverlayBitPosition != 0 || bit.Frames != 2 || bit.FirstFrame != 1 ||
		!bytes.Equal(bit.OverlayData, dataset.PackBits(embedded, rows, columns)) {
		t.Errorf("6004 is %+v, want its two frames' bits %v", bit, dataset.PackBits(embedded, rows, columns))
	}
	ds.Remove(tag.New(0x6000, 0x3000))
	ds.Remove(tag.New(0x6000, 0x0100))
	if _, err := overlays.FromDataset(ds); err == nil {
		t.Error("an overlay with no data was taken")
	}
}
