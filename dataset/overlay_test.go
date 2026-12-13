package dataset_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Overlay planes (PS3.3 C.9.2, C.9.3) were read by nothing: the overlays
// package was a manager with no reader, RenderFrame ignored 60xx, and a
// rendered picture over DICOMweb left out the graphics a viewer shows.

// overlayGroup adds an overlay plane of rows x columns to ds in group g,
// its frames' bits given as 0 and 1, row by row, frame after frame, packed
// with no padding (PS3.5 8.1.2). extra holds more attributes by element.
func overlayGroup(t *testing.T, ds *dataset.Dataset, g uint16, rows, columns int, origin [2]int16, bits []uint8, extra map[uint16]*dataelem.DataElement) {
	t.Helper()
	add := func(e *dataelem.DataElement) {
		ds.Remove(e.GetTag().(tag.Tag))
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	add(dataelem.NewDataElement(tag.New(g, 0x0010), dataelem.US, uint16(rows)))
	add(dataelem.NewDataElement(tag.New(g, 0x0011), dataelem.US, uint16(columns)))
	add(dataelem.NewDataElement(tag.New(g, 0x0040), dataelem.CS, "G "))
	o := binary.LittleEndian.AppendUint16(nil, uint16(origin[0]))
	o = binary.LittleEndian.AppendUint16(o, uint16(origin[1]))
	add(dataelem.NewDataElement(tag.New(g, 0x0050), dataelem.SS, o))
	add(dataelem.NewDataElement(tag.New(g, 0x0100), dataelem.US, uint16(1)))
	add(dataelem.NewDataElement(tag.New(g, 0x0102), dataelem.US, uint16(0)))
	if bits != nil {
		frames := len(bits) / (rows * columns)
		var planes [][]uint8
		for k := 0; k < frames; k++ {
			planes = append(planes, bits[k*rows*columns:(k+1)*rows*columns])
		}
		data := dataset.PackBits(planes, rows, columns)
		if len(data)%2 == 1 {
			data = append(data, 0)
		}
		add(dataelem.NewDataElement(tag.New(g, 0x3000), dataelem.OW, data))
	}
	for _, e := range extra {
		add(e)
	}
}

// alphaBits is the bits of a plane, 1 where its alpha is set, row by row.
func alphaBits(a *image.Alpha) []uint8 {
	out := make([]uint8, len(a.Pix))
	for i, v := range a.Pix {
		if v != 0 {
			out[i] = 1
		}
	}
	return out
}

func sameBits(a, b []uint8) bool { return string(a) == string(b) }

// rowsOf makes the one-row frames picture builds rows x columns.
func rowsOf(t *testing.T, ds *dataset.Dataset, rows, columns int) *dataset.Dataset {
	t.Helper()
	for element, v := range map[uint16]int{0x0010: rows, 0x0011: columns} {
		ds.Remove(tag.New(0x0028, element))
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, uint16(v))); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

// TestOverlaysReadsEveryGroup: each group 6000 to 601E, even, is listed
// with what it gives: origin, type, label, ROI statistics as given, a
// multi-frame overlay's frames and first frame, and an overlay embedded in
// a bit Bits Stored leaves unused. An odd group is private and is not one.
func TestOverlaysReadsEveryGroup(t *testing.T) {
	ds := rowsOf(t, picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", frames: 4, px: make([]byte, 4*2*3*2)}.dataset(), 2, 3)
	overlayGroup(t, ds, 0x6000, 2, 2, [2]int16{-1, 3}, []uint8{1, 0, 0, 1}, map[uint16]*dataelem.DataElement{
		0x1500: dataelem.NewDataElement(tag.New(0x6000, 0x1500), dataelem.LO, "MARK"),
		0x1301: dataelem.NewDataElement(tag.New(0x6000, 0x1301), dataelem.IS, "2 "),
		0x1302: dataelem.NewDataElement(tag.New(0x6000, 0x1302), dataelem.DS, "12.5"),
	})
	overlayGroup(t, ds, 0x6002, 1, 1, [2]int16{1, 1}, []uint8{1, 0, 1}, map[uint16]*dataelem.DataElement{
		0x0015: dataelem.NewDataElement(tag.New(0x6002, 0x0015), dataelem.IS, "3 "),
		0x0051: dataelem.NewDataElement(tag.New(0x6002, 0x0051), dataelem.US, uint16(2)),
	})
	overlayGroup(t, ds, 0x6004, 2, 3, [2]int16{1, 1}, nil, map[uint16]*dataelem.DataElement{
		0x0100: dataelem.NewDataElement(tag.New(0x6004, 0x0100), dataelem.US, uint16(16)),
		0x0102: dataelem.NewDataElement(tag.New(0x6004, 0x0102), dataelem.US, uint16(15)),
	})
	overlayGroup(t, ds, 0x6001, 1, 1, [2]int16{1, 1}, []uint8{1}, nil)
	list, err := ds.Overlays()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Group != 0x6000 || list[1].Group != 0x6002 || list[2].Group != 0x6004 {
		t.Fatalf("Overlays: %+v", list)
	}
	a, m, e := list[0], list[1], list[2]
	if a.Origin != [2]int{-1, 3} || a.Type != "G" || a.Label != "MARK" || !a.AllFrames ||
		a.ROIArea == nil || *a.ROIArea != 2 || a.ROIMean == nil || *a.ROIMean != 12.5 || a.ROIStdDev != nil {
		t.Errorf("6000: %+v", a)
	}
	if m.Frames != 3 || m.FirstFrame != 2 || m.AllFrames || m.Embedded {
		t.Errorf("6002: %+v", m)
	}
	if !e.Embedded || e.BitPosition != 15 {
		t.Errorf("6004: %+v", e)
	}
}

// TestOverlayPlane: a plane is its bits, placed by its origin in image
// coordinates; a multi-frame overlay has a plane for the image frames it
// starts at (PS3.3 C.9.3.1.1) and none for the others; an embedded overlay
// is the bit of each sample of the frame asked for.
func TestOverlayPlane(t *testing.T) {
	px := make([]byte, 0, 2*2*3*2)
	for i, v := range []uint16{0x8001, 2, 0x8003, 4, 5, 0x8006, 7, 0x8008, 9, 10, 11, 12} {
		_ = i
		px = binary.LittleEndian.AppendUint16(px, v)
	}
	ds := rowsOf(t, picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", frames: 2, px: px}.dataset(), 2, 3)
	overlayGroup(t, ds, 0x6000, 2, 2, [2]int16{0, 3}, []uint8{1, 0, 0, 1}, nil)
	// Three frames of 3 x 1 bits, the first drawn on image frame 2.
	overlayGroup(t, ds, 0x6002, 1, 3, [2]int16{2, 1}, []uint8{1, 0, 0, 0, 1, 0, 0, 0, 1}, map[uint16]*dataelem.DataElement{
		0x0015: dataelem.NewDataElement(tag.New(0x6002, 0x0015), dataelem.IS, "3 "),
		0x0051: dataelem.NewDataElement(tag.New(0x6002, 0x0051), dataelem.US, uint16(2)),
	})
	overlayGroup(t, ds, 0x6004, 2, 3, [2]int16{1, 1}, nil, map[uint16]*dataelem.DataElement{
		0x0100: dataelem.NewDataElement(tag.New(0x6004, 0x0100), dataelem.US, uint16(16)),
		0x0102: dataelem.NewDataElement(tag.New(0x6004, 0x0102), dataelem.US, uint16(15)),
	})
	list, _ := ds.Overlays()
	plane, ok, err := ds.OverlayPlane(list[0], 1)
	if err != nil || !ok {
		t.Fatalf("6000: %v %v", ok, err)
	}
	if plane.Bounds() != image.Rect(2, -1, 4, 1) || !sameBits(alphaBits(plane), []uint8{1, 0, 0, 1}) {
		t.Errorf("6000: bounds %v bits %v", plane.Bounds(), alphaBits(plane))
	}
	if _, ok, _ := ds.OverlayPlane(list[1], 0); ok {
		t.Error("6002 has a plane for image frame 1, before its Image Frame Origin of 2")
	}
	plane, ok, err = ds.OverlayPlane(list[1], 1)
	if err != nil || !ok || !sameBits(alphaBits(plane), []uint8{1, 0, 0}) || plane.Bounds() != image.Rect(0, 1, 3, 2) {
		t.Errorf("6002 on image frame 2: %v %v %v", ok, err, plane)
	}
	for f, want := range [][]uint8{{1, 0, 1, 0, 0, 1}, {0, 1, 0, 0, 0, 0}} {
		plane, ok, err := ds.OverlayPlane(list[2], f)
		if err != nil || !ok || !sameBits(alphaBits(plane), want) {
			t.Errorf("6004 frame %d: %v %v %v, want %v", f, ok, err, plane, want)
		}
	}
}

// An embedded overlay whose header claims 65535 by 65535 on an image of 2 by
// 3 has a plane of the image's size: only the image's samples carry its bits.
// Sized from the header, it took 4 GB.
func TestAnEmbeddedOverlayIsBoundedByTheImage(t *testing.T) {
	px := make([]byte, 0, 12)
	for _, v := range []uint16{0x8001, 2, 0x8003, 4, 5, 0x8006} {
		px = binary.LittleEndian.AppendUint16(px, v)
	}
	ds := rowsOf(t, picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", frames: 1, px: px}.dataset(), 2, 3)
	overlayGroup(t, ds, 0x6004, 65535, 65535, [2]int16{1, 1}, nil, map[uint16]*dataelem.DataElement{
		0x0100: dataelem.NewDataElement(tag.New(0x6004, 0x0100), dataelem.US, uint16(16)),
		0x0102: dataelem.NewDataElement(tag.New(0x6004, 0x0102), dataelem.US, uint16(15)),
	})
	list, err := ds.Overlays()
	if err != nil || len(list) != 1 {
		t.Fatalf("overlays %v %v", list, err)
	}
	plane, ok, err := ds.OverlayPlane(list[0], 0)
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if plane.Bounds() != image.Rect(0, 0, 3, 2) || !sameBits(alphaBits(plane), []uint8{1, 0, 1, 0, 0, 1}) {
		t.Errorf("bounds %v bits %v, want the 3 by 2 image and 1 0 1 0 0 1", plane.Bounds(), alphaBits(plane))
	}
}

// TestRenderBurnsOverlays: with no OverlayOptions nothing changes; with
// them every set bit of the overlays of the frame is drawn, at 255 or the
// level given, or in the color given, which makes the picture NRGBA. The
// part of a plane outside the image is left out, and an embedded overlay's
// bit is read from the raw sample while the sample is drawn masked to Bits
// Stored. RenderFramesFrom, which reads a band at a time, draws the same.
func TestRenderBurnsOverlays(t *testing.T) {
	px := make([]byte, 0, 2*3*2)
	for _, v := range []uint16{0, 0x8000, 100, 200, 0x8000 | 300, 400} {
		px = binary.LittleEndian.AppendUint16(px, v)
	}
	ds := picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", px: px,
		text: map[tag.Tag]string{tagWindowCenter: "200", tagWindowWidth: "401"}}.dataset()
	rowsOf(t, ds, 2, 3)
	plain := grays(t, ds, nil)
	// Two rows of three. 6000 hangs off the top left: only its bottom
	// right bit lands, on pixel (0, 0). 6004 is embedded at bit 15.
	overlayGroup(t, ds, 0x6000, 2, 2, [2]int16{0, 0}, []uint8{1, 1, 1, 1}, nil)
	overlayGroup(t, ds, 0x6004, 2, 3, [2]int16{1, 1}, nil, map[uint16]*dataelem.DataElement{
		0x0100: dataelem.NewDataElement(tag.New(0x6004, 0x0100), dataelem.US, uint16(16)),
		0x0102: dataelem.NewDataElement(tag.New(0x6004, 0x0102), dataelem.US, uint16(15)),
	})
	if got := grays(t, ds, nil); !sameLevels(got, plain) {
		t.Errorf("no OverlayOptions: %v, want the picture as before %v", got, plain)
	}
	want := append([]uint8(nil), plain...)
	want[0], want[1], want[4] = 255, 255, 255
	if got := grays(t, ds, &dataset.RenderOptions{Overlays: &dataset.OverlayOptions{}}); !sameLevels(got, want) {
		t.Errorf("every overlay: %v, want %v", got, want)
	}
	// The embedded bit is not part of the value: pixel 1 is 0 under the
	// window, as pixel 0 is.
	if plain[1] != plain[0] {
		t.Errorf("an embedded overlay's bit changed the sample drawn: %v", plain)
	}
	level := uint8(9)
	only := append([]uint8(nil), plain...)
	only[0] = 9
	got := grays(t, ds, &dataset.RenderOptions{Overlays: &dataset.OverlayOptions{Groups: []uint16{0x6000}, Level: &level}})
	if !sameLevels(got, only) {
		t.Errorf("6000 at level 9: %v, want %v", got, only)
	}
	img, err := ds.RenderFrame(0, &dataset.RenderOptions{Overlays: &dataset.OverlayOptions{Color: &color.NRGBA{R: 255, A: 255}}})
	if err != nil {
		t.Fatal(err)
	}
	rgba, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("a colored overlay gave %T", img)
	}
	if c := rgba.NRGBAAt(1, 0); c != (color.NRGBA{R: 255, A: 255}) {
		t.Errorf("pixel (1, 0) is %v, want red", c)
	}
	if c := rgba.NRGBAAt(2, 0); c != (color.NRGBA{R: plain[2], G: plain[2], B: plain[2], A: 255}) {
		t.Errorf("pixel (2, 0) is %v, want gray %d", c, plain[2])
	}
	if _, err := ds.RenderFrame(0, &dataset.RenderOptions{Overlays: &dataset.OverlayOptions{Groups: []uint16{0x6008}}}); err == nil ||
		!strings.Contains(err.Error(), "6008") {
		t.Errorf("an overlay the image lacks: %v", err)
	}
	var banded []uint8
	err = ds.RenderFramesFrom(memoryFrames{ds}, []int{0}, &dataset.RenderOptions{Overlays: &dataset.OverlayOptions{}},
		func(_ int, img image.Image) error {
			b := img.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					banded = append(banded, color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y)
				}
			}
			return nil
		})
	if err != nil || !sameLevels(banded, want) {
		t.Errorf("RenderFramesFrom: %v %v, want %v", banded, err, want)
	}
}

// memoryFrames reads the native frames of a data set that holds them, as a
// FrameReader reads them from a file.
type memoryFrames struct{ ds *dataset.Dataset }

func (m memoryFrames) frame(i int) ([]byte, error) {
	px, err := m.ds.DecodedPixelDataContext(context.Background())
	if err != nil {
		return nil, err
	}
	info, err := m.ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}
	n := info.Rows * info.Columns * info.SamplesPerPixel * info.BitsAllocated / 8
	return px[i*n : (i+1)*n], nil
}

func (m memoryFrames) ReadFrame(i int) ([]byte, error) { return m.frame(i) }

func (m memoryFrames) ReadFrameBytes(i int, offset int64, p []byte) error {
	f, err := m.frame(i)
	if err != nil {
		return err
	}
	copy(p, f[offset:])
	return nil
}

// An overlay group whose Overlay Data is there but empty holds its plane in
// the pixels like one without it. Its bit is one outside the stored bits,
// which High Bit places (PS3.5 8.1.2): with Bits Stored 12 and High Bit 15
// those are bits 4 to 15, so bit 0 may hold an overlay and bit 12 may not.
func TestAnEmbeddedOverlayIsReadFromTheBitsHighBitLeavesFree(t *testing.T) {
	px := make([]byte, 0, 12)
	for _, v := range []uint16{0x8011, 0x0020, 0x8031, 0x0040, 0x0050, 0x8061} {
		px = binary.LittleEndian.AppendUint16(px, v)
	}
	ds := rowsOf(t, picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", frames: 1, px: px}.dataset(), 2, 3)
	ds.Remove(tag.New(0x0028, 0x0102))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, uint16(15))); err != nil {
		t.Fatal(err)
	}
	embedded := func(position uint16) map[uint16]*dataelem.DataElement {
		return map[uint16]*dataelem.DataElement{
			0x0100: dataelem.NewDataElement(tag.New(0x6000, 0x0100), dataelem.US, uint16(16)),
			0x0102: dataelem.NewDataElement(tag.New(0x6000, 0x0102), dataelem.US, position),
			0x3000: dataelem.NewDataElement(tag.New(0x6000, 0x3000), dataelem.OW, []byte{}),
		}
	}
	overlayGroup(t, ds, 0x6000, 2, 3, [2]int16{1, 1}, nil, embedded(0))
	list, err := ds.Overlays()
	if err != nil || len(list) != 1 || !list[0].Embedded || list[0].BitPosition != 0 {
		t.Fatalf("bit 0 with empty Overlay Data: %+v %v, want an overlay embedded in bit 0", list, err)
	}
	plane, ok, err := ds.OverlayPlane(list[0], 0)
	if err != nil || !ok || !sameBits(alphaBits(plane), []uint8{1, 0, 1, 0, 0, 1}) {
		t.Errorf("bit 0 plane: %v %v %v, want 1 0 1 0 0 1", ok, err, plane)
	}
	overlayGroup(t, ds, 0x6000, 2, 3, [2]int16{1, 1}, nil, embedded(12))
	if list, _ := ds.Overlays(); len(list) != 1 || list[0].Embedded {
		t.Errorf("bit 12 is stored bit 8 of the image, yet the overlay is embedded there: %+v", list)
	}
}

func TestFreeBitFollowsHighBit(t *testing.T) {
	for _, c := range []struct {
		allocated, stored, high int
		free                    []int
	}{
		{16, 12, 11, []int{12, 13, 14, 15}},
		{16, 12, 15, []int{0, 1, 2, 3}},
		{16, 12, 13, []int{0, 1, 14, 15}},
		{16, 12, 3, []int{12, 13, 14, 15}}, // a High Bit that does not fit is Bits Stored - 1
		{16, 16, 15, nil},
	} {
		info := dataset.PixelDataInfo{BitsAllocated: c.allocated, BitsStored: c.stored, HighBit: c.high}
		var free []int
		for p := -1; p <= c.allocated; p++ {
			if info.FreeBit(p) {
				free = append(free, p)
			}
		}
		if fmt.Sprint(free) != fmt.Sprint(c.free) {
			t.Errorf("%d/%d/%d: free bits %v, want %v", c.allocated, c.stored, c.high, free, c.free)
		}
	}
}
