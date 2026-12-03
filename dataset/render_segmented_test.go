package dataset_test

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Segmented Palette Color Lookup Tables (PS3.3 C.7.9.2) describe a palette
// as segments: discrete (opcode 0, its entries), linear (opcode 1, a line
// from the last entry to a new one) and indirect (opcode 2, a copy of
// segments elsewhere in the table, at a byte offset from its start).

// segmentedPalette is a PALETTE COLOR image of one row whose pixels are 0
// to count-1, with a 16-bit descriptor of count entries and the three
// segmented tables given as words.
func segmentedPalette(count int, red, green, blue []int) *dataset.Dataset {
	px := make([]byte, count)
	for i := range px {
		px[i] = byte(i)
	}
	ds := picture{allocated: 8, stored: 8, photometric: "PALETTE COLOR", px: px}.dataset()
	descriptor := words(count, 0, 16)
	for i, table := range [][]int{red, green, blue} {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1101+uint16(i)), dataelem.US, descriptor))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1221+uint16(i)), dataelem.OW, words(table...)))
	}
	return ds
}

// TestRenderSegmentedPalette: every kind of segment expands as PS3.3
// C.7.9.2 says, a linear segment rounded as the reference implementation
// rounds it, an indirect one copying from the byte its offset names, and a
// trailing null word ignored.
func TestRenderSegmentedPalette(t *testing.T) {
	red := []int{
		0, 3, 0x0000, 0x1000, 0x2000, // discrete, at byte 0
		1, 4, 0x6000, // linear: 3000, 4000, 5000, 6000
		2, 1, 0, 0, // indirect: the discrete segment at byte 0 again
	}
	green := []int{
		0, 2, 0xFF00, 0x0000, // discrete, at byte 0
		0, 1, 0x8000, // discrete, at byte 8
		1, 3, 0x2000, // linear down: 6000, 4000, 2000
		2, 2, 8, 0, // indirect: the two segments from byte 8
	}
	blue := []int{
		0, 1, 0,
		1, 9, 0xFFFF, // i * 65535 / 9, rounded half to even
		0, // a trailing null
	}
	ds := segmentedPalette(10, red, green, blue)
	wantRed := []uint8{0x00, 0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x00, 0x10, 0x20}
	wantGreen := []uint8{0xFF, 0x00, 0x80, 0x60, 0x40, 0x20, 0x80, 0x60, 0x40, 0x20}
	wantBlue := []uint8{0, 28, 56, 85, 113, 142, 170, 199, 227, 255}
	img, err := ds.RenderFrame(0, nil)
	if err != nil {
		t.Fatalf("RenderFrame: %v", err)
	}
	for i := 0; i < 10; i++ {
		want := color.NRGBA{wantRed[i], wantGreen[i], wantBlue[i], 255}
		if got := img.(*image.NRGBA).NRGBAAt(i, 0); got != want {
			t.Errorf("index %d rendered as %v, want %v", i, got, want)
		}
	}
}

// TestRenderSegmentedPaletteRefusesWhatTheStandardDoesNot: a table that
// starts with a line from nowhere, copies an indirect segment, points
// outside itself, runs past its data, has an unknown opcode, or expands to
// fewer entries than its descriptor says is refused, not guessed at.
func TestRenderSegmentedPaletteRefusesWhatTheStandardDoesNot(t *testing.T) {
	good := []int{0, 4, 1, 2, 3, 4}
	for name, table := range map[string][]int{
		"linear first":          {1, 4, 0x6000},
		"indirect first":        {2, 1, 0, 0},
		"indirect to indirect":  {0, 1, 1, 2, 1, 0, 0, 2, 1, 6, 0},
		"offset past the table": {0, 2, 1, 2, 2, 1, 0x00FF, 0},
		"offset inside a word":  {0, 2, 1, 2, 2, 1, 1, 0},
		"discrete past the end": {0, 9, 1, 2},
		"unknown opcode":        {0, 2, 1, 2, 3, 2, 4, 5},
		"too few entries":       {0, 3, 1, 2, 3},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := segmentedPalette(4, table, good, good).RenderFrame(0, nil); err == nil {
				t.Error("rendered")
			}
		})
	}
}

// TestRenderSegmentedPaletteIsBounded: indirect segments each copying tens
// of thousands of segments that add nothing, the way a hostile file would
// make expansion loop, are refused quickly, and a table of more entries than
// its descriptor is cut at the descriptor.
func TestRenderSegmentedPaletteIsBounded(t *testing.T) {
	const empties = 30000
	var table []int
	for i := 0; i < empties; i++ {
		table = append(table, 0, 0) // a discrete segment of no entries
	}
	for i := 0; i < 2000; i++ {
		table = append(table, 2, empties, 0, 0)
	}
	table = append(table, 0, 4, 1, 2, 3, 4)
	start := time.Now()
	_, err := segmentedPalette(4, table, table, table).RenderFrame(0, nil)
	if err == nil {
		t.Error("a table that copies sixty million empty segments was rendered")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("refusing it took %v", elapsed)
	}

	long := []int{0, 2, 0x1000, 0x2000, 1, 0xFFFF, 0xF000}
	if _, err := segmentedPalette(4, long, long, long).RenderFrame(0, nil); err != nil {
		t.Errorf("a table longer than its descriptor: %v", err)
	}
}
