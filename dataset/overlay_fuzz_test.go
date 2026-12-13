package dataset_test

import (
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// FuzzOverlays reads overlay groups of any shape, over an image of any
// shape: Overlays, OverlayPlane of each frame and RenderFrame with the
// overlays burnt in may refuse them, and must never panic or read outside
// what the data set holds.
//
//	go test ./dataset/ -run='^$' -fuzz='^FuzzOverlays$' -fuzztime=60s
func FuzzOverlays(f *testing.F) {
	f.Add(uint8(4), uint8(5), int16(1), int16(1), "", uint16(0), uint16(1), uint16(0), []byte{0xA5, 0x5A, 0xFF},
		uint8(4), uint8(5), uint8(1), uint16(8), uint16(8), []byte{1, 2, 3})
	f.Add(uint8(3), uint8(3), int16(-1), int16(2), "3", uint16(2), uint16(1), uint16(0), []byte{0xFF, 0xFF, 0xFF, 0xFF},
		uint8(4), uint8(4), uint8(4), uint16(8), uint16(8), []byte{9})
	f.Add(uint8(6), uint8(2), int16(1), int16(1), "", uint16(0), uint16(16), uint16(12), []byte(nil),
		uint8(6), uint8(2), uint8(2), uint16(16), uint16(12), []byte{0, 0x10, 0, 0x20})
	f.Fuzz(func(t *testing.T, oRows, oColumns uint8, originRow, originColumn int16, frames string, first uint16,
		bitsAllocated, bitPosition uint16, data []byte, rows, columns, imageFrames uint8, allocated, stored uint16,
		pixels []byte) {
		if len(data) > 1<<12 || len(pixels) > 1<<12 {
			return
		}
		ds := dataset.NewDataset()
		ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
		need := int(rows) * int(columns) * max(int(imageFrames), 1) * int(allocated+7) / 8
		if need > 1<<16 {
			return
		}
		px := make([]byte, need)
		copy(px, pixels)
		if len(px)%2 == 1 {
			px = append(px, 0)
		}
		origin := binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, uint16(originRow)), uint16(originColumn))
		elements := []*dataelem.DataElement{
			dataelem.NewDataElement(tag.New(0x0028, 0x0002), dataelem.US, uint16(1)),
			dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"),
			dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, itoa(int(imageFrames))),
			dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, uint16(rows)),
			dataelem.NewDataElement(tag.New(0x0028, 0x0011), dataelem.US, uint16(columns)),
			dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, allocated),
			dataelem.NewDataElement(tag.New(0x0028, 0x0101), dataelem.US, stored),
			dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, stored-1),
			dataelem.NewDataElement(tag.New(0x0028, 0x0103), dataelem.US, uint16(0)),
			dataelem.NewDataElement(tag.New(0x6000, 0x0010), dataelem.US, uint16(oRows)),
			dataelem.NewDataElement(tag.New(0x6000, 0x0011), dataelem.US, uint16(oColumns)),
			dataelem.NewDataElement(tag.New(0x6000, 0x0050), dataelem.SS, origin),
			dataelem.NewDataElement(tag.New(0x6000, 0x0100), dataelem.US, bitsAllocated),
			dataelem.NewDataElement(tag.New(0x6000, 0x0102), dataelem.US, bitPosition),
			dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW, px),
		}
		if frames != "" {
			elements = append(elements, dataelem.NewDataElement(tag.New(0x6000, 0x0015), dataelem.IS, frames))
		}
		if first != 0 {
			elements = append(elements, dataelem.NewDataElement(tag.New(0x6000, 0x0051), dataelem.US, first))
		}
		if data != nil {
			if len(data)%2 == 1 {
				data = append(data, 0)
			}
			elements = append(elements, dataelem.NewDataElement(tag.New(0x6000, 0x3000), dataelem.OW, data))
		}
		for _, e := range elements {
			if err := ds.Add(e); err != nil {
				return
			}
		}
		list, err := ds.Overlays()
		if err != nil {
			return
		}
		for _, o := range list {
			for f := -1; f <= int(imageFrames); f++ {
				plane, ok, err := ds.OverlayPlane(o, f)
				if err == nil && ok && (plane.Rect.Dx() != o.Columns || plane.Rect.Dy() != o.Rows) {
					t.Fatalf("frame %d: a plane of %v for an overlay of %dx%d", f, plane.Rect, o.Columns, o.Rows)
				}
			}
		}
		for f := 0; f < int(imageFrames) && f < 3; f++ {
			_, _ = ds.RenderFrame(f, &dataset.RenderOptions{Overlays: &dataset.OverlayOptions{}})
		}
	})
}
