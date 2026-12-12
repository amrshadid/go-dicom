package anonymize

import (
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Overlays under the Basic Profile (PS3.15 Table E.1-1, PS3.3 C.9.2).
//
// Table E.1-1 names Overlay Data and Overlay Comments, (60xx,3000) and
// (60xx,4000), with X. The rest of an overlay group is the Overlay Plane
// module that describes the plane: Overlay Rows and Columns, Origin, a
// Description, Label, Subtype and Type, and for a group left without its
// Overlay Data that is a plane with nothing in it (and Type 1 attributes
// missing, so the file no longer validates). So the whole group goes with its
// data. The row for curves, (50xx,xxxx), is already the whole group.
//
// An overlay need not be a plane of its own: Overlay Bits Allocated 16 and an
// Overlay Bit Position put it in a bit of every Pixel Data sample that Bits
// Stored does not use, and there is then no Overlay Data to remove (PS3.5
// 8.1.2, retired). Removing the attributes would leave the bit set in the
// pixels, which a viewer that does not know the group shows as noise or as the
// annotation; the bit is set to zero.

var tagPixelDataElement = tag.New(0x7FE0, 0x0010)

// Elements of an overlay group, by element number.
const (
	overlayBitsAllocated = 0x0100
	overlayBitPosition   = 0x0102
	overlayData          = 0x3000
	overlayDescription   = 0x0022
	overlayLabel         = 0x1500
)

// isOverlayGroup reports whether g is one of the groups 6000 to 601E, even,
// that the standard gives to overlays (PS3.5 7.6). An odd group is private.
func isOverlayGroup(g uint16) bool { return inRepeatingGroup(g, 0x6000) }

// overlayGroupDecision is the decision for an attribute of an overlay group
// that Table E.1-1 does not name, for the walk and for Explain, and whether
// there is one: it is the decision for the group's Overlay Data when that is
// removal, whichever column gave it, as the code and the column of the row
// that names Overlay Data, with the removal applied to the group.
//
// The caller holds a's lock. A custom action of the caller on the group's
// Overlay Data decides for the group, as on the attribute: keeping the data
// keeps the group.
func (a *Anonymizer) overlayGroupDecision(t tag.Tag) (Decision, bool) {
	if !isOverlayGroup(t.Group()) {
		return Decision{}, false
	}
	data := tag.New(t.Group(), overlayData)
	row, ok := lookupRow(data)
	if !ok {
		return Decision{}, false
	}
	var d Decision
	if action, custom := a.customActions[data]; custom {
		d = Decision{Code: actionCode(action), Column: ColumnBasic, Action: action}
	} else if od, ok := a.opts.optionDecision(data, row); ok {
		d = od
	} else {
		d = Decision{Code: row.codes[ColumnBasic], Column: ColumnBasic, Action: basicAction(data, row)}
	}
	if d.Action != ActionRemove {
		// Under Clean Graphics an overlay that is kept keeps its group, and
		// the text of its Description and Label is cleaned, as its Comments
		// are by their own row (graphics.go).
		if e := t.Element(); (e == overlayDescription || e == overlayLabel) &&
			d.Column == ColumnCleanGraphics && d.Action == ActionClean {
			return d, true
		}
		return Decision{}, false
	}
	return d, true
}

// clearEmbeddedOverlays clears the bits of the overlays embedded in the pixels
// (clearEmbeddedBits), and then settles the overlay groups Clean Graphics
// removes (graphicsOverlays).
func (a *Anonymizer) clearEmbeddedOverlays(ds *dataset.Dataset) error {
	if err := a.clearEmbeddedBits(ds); err != nil {
		return err
	}
	a.graphicsOverlays(ds)
	return nil
}

// clearEmbeddedBits sets to zero, in native Pixel Data, the bit of every
// overlay that is embedded in it and whose group is about to be removed.
// An overlay is embedded when its group has no Overlay Data, or an empty
// one, Overlay Bits Allocated is above 1, and Overlay Bit Position is a bit
// the samples hold outside the stored bits High Bit and Bits Stored give
// (dataset.PixelDataInfo.FreeBit). This is dataset.Dataset.Overlays' rule less
// its need for Overlay Rows and Columns: a group that lacks them is no plane
// to draw, and its bit is still cleared. Pixel Data left in the file is cleared as it
// is written, a frame's worth at a time: see [dataset.Dataset.ClearPixelBits].
//
// Compressed Pixel Data is left as it is: the standard allows an embedded
// overlay in native Pixel Data only, and the bit of a compressed frame is not
// one a codestream carries apart. A data set with no Pixel Data, or one that
// does not describe an image, has nothing to clear.
func (a *Anonymizer) clearEmbeddedBits(ds *dataset.Dataset) error {
	if _, ok := ds.Get(tagPixelDataElement); !ok {
		return nil
	}
	var groups []uint16
	seen := map[uint16]bool{}
	for _, t := range ds.Tags() {
		g := t.Group()
		if isOverlayGroup(g) && !seen[g] {
			seen[g] = true
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		return nil
	}
	if syntax := ds.TransferSyntaxUID(); syntax != "" && compress.IsEncapsulated(syntax) {
		return nil
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil
	}
	var bits []int
	for _, g := range groups {
		if ds.HasOverlayData(g) {
			continue
		}
		allocated, okA := ds.Uint(tag.New(g, overlayBitsAllocated))
		position, okP := ds.Uint(tag.New(g, overlayBitPosition))
		if !okA || !okP || allocated <= 1 {
			continue
		}
		if position > math.MaxInt32 || !info.FreeBit(int(position)) {
			continue
		}
		a.mu.RLock()
		_, removed := a.overlayGroupDecision(tag.New(g, 0x0010))
		a.mu.RUnlock()
		// Clean Graphics keeps a plane of its own, never one in the pixels:
		// there is no Overlay Data to have looked at.
		if removed || a.opts.CleanGraphics {
			bits = append(bits, int(position))
		}
	}
	if len(bits) == 0 {
		return nil
	}
	if err := ds.ClearPixelBits(bits...); err != nil {
		return fmt.Errorf("anonymize: clearing an embedded overlay: %w", err)
	}
	return nil
}
