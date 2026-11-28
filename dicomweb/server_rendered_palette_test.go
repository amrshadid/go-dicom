package dicomweb

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// TestRenderedPaletteColorKeepsItsLookupTables: the read that finds the
// frames leaves binary values over its threshold in the file, and a palette
// is 512 bytes a channel or more. The tables are needed to draw the frame,
// so they are kept, and a palette color image renders instead of failing.
func TestRenderedPaletteColorKeepsItsLookupTables(t *testing.T) {
	ds := multiFrame(t, "1.2.3.40", 1, 16, 16)
	set := func(e uint16, vr dataelem.VR, value any) {
		ds.Remove(tag.New(0x0028, e))
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, e), vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	set(0x0004, dataelem.CS, "PALETTE COLOR")
	for channel, descriptor := range []uint16{0x1101, 0x1102, 0x1103} {
		set(descriptor, dataelem.US, []uint16{256, 0, 16})
		table := make([]byte, 512)
		for entry := 0; entry < 256; entry++ {
			table[2*entry+1] = byte(entry * (channel + 1))
		}
		set(descriptor+0x100, dataelem.OW, table)
	}
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.40", file)

	response, body := get(t, backend, heldInstances+"1.2.3.40/frames/1/rendered", "Accept", mediaPNG)
	img := decodePNG(t, response, body)
	lit := false
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			r, g, b = r>>8, g>>8, b>>8
			if g != (2*r)&255 || b != (3*r)&255 {
				t.Fatalf("pixel %d,%d is %d,%d,%d; the tables map an entry n to n,2n,3n", x, y, r, g, b)
			}
			lit = lit || r > 0
		}
	}
	if !lit {
		t.Error("every pixel is black")
	}
}
