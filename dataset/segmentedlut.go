package dataset

import (
	"fmt"
	"slices"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/render"
)

// segmentedPaletteTable is the palette table of a Segmented Palette Color
// Lookup Table Data element, its descriptor already read, as 8-bit entries
// by the rule an ordinary table follows: 16-bit entries keep their high
// byte, unless none of them is above 255, which is a table of 8-bit values
// declared as 16.
func segmentedPaletteTable(element *dataelem.DataElement, name string, first, count, bits int) (paletteTable, error) {
	raw, err := extractBytesValue(element)
	if err != nil {
		return paletteTable{}, fmt.Errorf("render: Segmented %s Palette Color Lookup Table Data: %w", name, err)
	}
	entries, err := render.ExpandSegmentedLUT(raw, count, bits)
	if err != nil {
		return paletteTable{}, fmt.Errorf("render: Segmented %s Palette Color Lookup Table Data: %w", name, err)
	}
	shift := uint(8)
	if bits == 8 || slices.Max(entries) < 256 {
		shift = 0
	}
	table := paletteTable{first: first, entries: make([]uint8, count)}
	for i, v := range entries {
		table.entries[i] = uint8(v >> shift)
	}
	return table, nil
}
