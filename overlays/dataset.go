package overlays

import (
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
)

// FromDataset returns a manager holding the overlay planes of ds (PS3.3
// C.9), one OverlayGroup for each group Dataset.Overlays lists, read by
// Dataset.OverlayPlane. GroupNumber is the overlay's own group, 0x6000 to
// 0x601E, even.
//
// OverlayData holds the plane's bits packed as Overlay Data packs them, the
// first pixel in the low bit of the first byte, row by row and each frame
// after the one before with no padding (PS3.5 8.1.2), so ExtractBitPlane
// reads the first frame. An overlay embedded in the unused bits of the pixel
// data, a retired form, is unpacked into that form too: OverlayBitsAllocated
// 1 and OverlayBitPosition 0, with one frame for each image frame it is drawn
// on. An overlay whose bits cannot be read is an error that names its group.
func FromDataset(ds *dataset.Dataset) (*OverlayManager, error) {
	list, err := ds.Overlays()
	if err != nil {
		return nil, err
	}
	om := NewOverlayManager()
	for _, o := range list {
		group := &OverlayGroup{
			GroupNumber:          o.Group,
			OverlayRows:          o.Rows,
			OverlayColumns:       o.Columns,
			OverlayLabel:         o.Label,
			OverlayType:          o.Type,
			OverlaySubtype:       o.Subtype,
			OverlayDescription:   o.Description,
			OverlayBitsAllocated: 1,
			OriginRow:            o.Origin[0],
			OriginColumn:         o.Origin[1],
			Frames:               o.Frames,
			FirstFrame:           o.FirstFrame,
		}
		first, frames := o.FirstFrame-1, o.Frames
		if o.AllFrames {
			first, frames = 0, 1
			if o.Embedded {
				// Each image frame's samples hold their own bits.
				info, err := ds.GetPixelDataInfo()
				if err != nil {
					return nil, fmt.Errorf("overlays: overlay %04X: %w", o.Group, err)
				}
				frames = info.NumberOfFrames
				group.Frames, group.FirstFrame = frames, 1
			}
		}
		planes := make([][]uint8, 0, frames)
		for f := first; f < first+frames; f++ {
			plane, ok, err := ds.OverlayPlane(o, f)
			if err != nil {
				return nil, fmt.Errorf("overlays: overlay %04X: %w", o.Group, err)
			}
			if !ok {
				return nil, fmt.Errorf("overlays: overlay %04X has no plane for image frame %d", o.Group, f+1)
			}
			bits := make([]uint8, len(plane.Pix))
			for i, a := range plane.Pix {
				bits[i] = a >> 7
			}
			planes = append(planes, bits)
		}
		group.OverlayData = dataset.PackBits(planes, o.Rows, o.Columns)
		if err := om.AddOverlay(group); err != nil {
			return nil, err
		}
	}
	return om, nil
}
