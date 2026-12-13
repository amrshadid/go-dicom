package dataset

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/amrshadid/go-dicom/tag"
)

// Overlay planes (PS3.3 C.9.2, Overlay Plane Module, and C.9.3, Multi-frame
// Overlay Module): bit planes in the repeating groups 6000 to 601E, even,
// drawn over an image. This file is the one reader of them: rendering burns
// them in, and the overlays package, the DICOMweb server and presentation
// states (a bitmap shutter is an overlay plane) read them here.
// De-identification keeps its own, wider test for an embedded overlay, so
// that it clears the bit of a group too incomplete to be drawn.

// FreeBit reports whether bit position of a sample is one the image does
// not use, and so one an overlay may be embedded in (PS3.3 C.9.2.1.3): a bit
// of Bits Allocated outside High Bit - Bits Stored + 1 to High Bit, the bits
// the image's values are stored in (PS3.5 8.1.2). A High Bit that does not
// fit Bits Stored and Bits Allocated is taken as Bits Stored - 1.
func (p PixelDataInfo) FreeBit(position int) bool {
	if position < 0 || position >= p.BitsAllocated {
		return false
	}
	high := p.HighBit
	if high < p.BitsStored-1 || high >= p.BitsAllocated {
		high = p.BitsStored - 1
	}
	return position < high-p.BitsStored+1 || position > high
}

// HasOverlayData reports whether overlay group holds Overlay Data
// (60xx,3000) with a value. A group without one, or with an empty one, has
// no plane of its own: its overlay, if any, is a bit of the pixels.
func (ds *Dataset) HasOverlayData(group uint16) bool {
	elem, ok := ds.Get(tag.New(group, overlayDataElement))
	if !ok {
		return false
	}
	switch v := elem.GetValue().(type) {
	case nil:
		return false
	case []byte:
		return len(v) > 0
	case interface{ Len() int64 }:
		return v.Len() > 0
	}
	b, ok := elem.Bytes()
	return !ok || len(b) > 0
}

// The elements of an overlay group, by element number.
const (
	overlayRowsElement        = 0x0010
	overlayColumnsElement     = 0x0011
	overlayFramesElement      = 0x0015
	overlayDescriptionElement = 0x0022
	overlayTypeElement        = 0x0040
	overlaySubtypeElement     = 0x0045
	overlayOriginElement      = 0x0050
	overlayFirstFrameElement  = 0x0051
	overlayBitsElement        = 0x0100
	overlayBitPosElement      = 0x0102
	overlayROIAreaElement     = 0x1301
	overlayROIMeanElement     = 0x1302
	overlayROIStdDevElement   = 0x1303
	overlayLabelElement       = 0x1500
	overlayDataElement        = 0x3000
)

// Overlay is one overlay plane of a data set, as its group describes it.
type Overlay struct {
	// Group is the overlay's group, 0x6000 to 0x601E, even (PS3.5 7.6).
	Group uint16
	// Rows and Columns are Overlay Rows and Overlay Columns (60xx,0010 and
	// 0011), the size of the plane.
	Rows, Columns int
	// Origin is Overlay Origin (60xx,0050), the image pixel of the plane's
	// first point as row and column, 1 and 1 for the image's top left
	// pixel. Below 1 puts the plane above or left of the image; the part of
	// the plane outside the image is not drawn. 1 and 1 when absent.
	Origin [2]int
	// Type is Overlay Type (60xx,0040): G for graphics, R for a region of
	// interest (C.9.2.1.1). Both are drawn alike, as bits.
	Type string
	// Subtype, Label and Description are Overlay Subtype (60xx,0045),
	// Overlay Label (60xx,1500) and Overlay Description (60xx,0022).
	Subtype, Label, Description string
	// Frames is Number of Frames in Overlay (60xx,0015), and FirstFrame is
	// Image Frame Origin (60xx,0051), the image frame, counted from 1, of
	// the plane's first frame (C.9.3.1.1); 1 each when absent.
	Frames, FirstFrame int
	// AllFrames is set when the group gives neither Number of Frames in
	// Overlay nor Image Frame Origin: its one plane is drawn on every frame
	// of the image (C.9.2.1.4).
	AllFrames bool
	// Embedded is set for an overlay held in a bit of each Pixel Data
	// sample that Bits Stored leaves unused, at BitPosition: Overlay Bits
	// Allocated above 1 and no Overlay Data, a form PS3.3 C.9.2 has retired
	// and old files still hold. An overlay with Overlay Data has it, in
	// Overlay Data (60xx,3000), and BitPosition 0.
	Embedded    bool
	BitPosition int
	// ROIArea, ROIMean and ROIStdDev are ROI Area, ROI Mean and ROI
	// Standard Deviation (60xx,1301 to 1303), as given (C.9.2.1.2); nil
	// when absent. They are not drawn.
	ROIArea, ROIMean, ROIStdDev *float64
}

// Overlays lists the overlay planes of the data set, by group: every group
// 6000 to 601E, even, that gives Overlay Rows and Overlay Columns. A group
// that holds no Overlay Data and is no embedded overlay is listed too;
// OverlayPlane refuses it. An overlay in a bit of the samples is Embedded
// when Overlay Bits Allocated is above 1 and the bit is one the samples hold
// and Bits Stored does not use.
func (ds *Dataset) Overlays() ([]Overlay, error) {
	var out []Overlay
	for g := uint16(0x6000); g <= 0x601E; g += 2 {
		rows, okRows := ds.Uint(tag.New(g, overlayRowsElement))
		columns, okColumns := ds.Uint(tag.New(g, overlayColumnsElement))
		if !okRows || !okColumns || rows == 0 || columns == 0 || rows > math.MaxInt32 || columns > math.MaxInt32 {
			continue
		}
		o := Overlay{Group: g, Rows: int(rows), Columns: int(columns), Origin: [2]int{1, 1}, Frames: 1, FirstFrame: 1,
			Type:        ds.TextOrEmpty(tag.New(g, overlayTypeElement)),
			Subtype:     ds.TextOrEmpty(tag.New(g, overlaySubtypeElement)),
			Label:       ds.TextOrEmpty(tag.New(g, overlayLabelElement)),
			Description: ds.TextOrEmpty(tag.New(g, overlayDescriptionElement)),
		}
		if v := ds.Ints(tag.New(g, overlayOriginElement)); len(v) == 2 {
			o.Origin = [2]int{v[0], v[1]}
		}
		frames := ds.Ints(tag.New(g, overlayFramesElement))
		first, hasFirst := ds.Uint(tag.New(g, overlayFirstFrameElement))
		o.AllFrames = len(frames) == 0 && !hasFirst
		if len(frames) > 0 && frames[0] > 0 {
			o.Frames = frames[0]
		}
		if hasFirst && first > 0 && first <= math.MaxInt32 {
			o.FirstFrame = int(first)
		}
		if !ds.HasOverlayData(g) {
			bits, _ := ds.Uint(tag.New(g, overlayBitsElement))
			position, okPosition := ds.Uint(tag.New(g, overlayBitPosElement))
			if info, err := ds.pixelDescription(); err == nil && okPosition && bits > 1 && ds.floatSamples() == 0 &&
				position <= math.MaxInt32 && info.FreeBit(int(position)) {
				o.Embedded, o.BitPosition = true, int(position)
			}
		}
		for _, roi := range []struct {
			element uint16
			into    **float64
		}{{overlayROIAreaElement, &o.ROIArea}, {overlayROIMeanElement, &o.ROIMean}, {overlayROIStdDevElement, &o.ROIStdDev}} {
			if v, ok := numberOf(ds, tag.New(g, roi.element)); ok {
				*roi.into = &v
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// PlaneFrame is the frame of o, counted from 0, drawn on image frame f,
// counted from 0, and false when o has none for it (C.9.3.1.1).
func (o Overlay) PlaneFrame(f int) (int, bool) {
	if o.AllFrames {
		return 0, true
	}
	k := f + 1 - o.FirstFrame
	return k, k >= 0 && k < o.Frames
}

// overlayPlaneBits is the Overlay Data of o, every frame's bits one after
// another with no padding (PS3.5 8.1.2), checked to hold them all.
func (ds *Dataset) overlayPlaneBits(o Overlay) ([]byte, error) {
	elem, ok := ds.Get(tag.New(o.Group, overlayDataElement))
	if !ok {
		return nil, fmt.Errorf("dataset: overlay %04X has no Overlay Data (60xx,3000) and is not embedded in the pixels", o.Group)
	}
	data, ok := elem.Bytes()
	if !ok {
		return nil, fmt.Errorf("dataset: the Overlay Data of overlay %04X is not held in memory", o.Group)
	}
	per, ok := frameBitCount(o.Rows, o.Columns)
	if !ok || o.Frames > math.MaxInt/per || int64(len(data))*8 < int64(o.Frames)*int64(per) {
		return nil, fmt.Errorf("dataset: overlay %04X holds %d bytes of Overlay Data and %d frames of %dx%d need %d bits",
			o.Group, len(data), o.Frames, o.Columns, o.Rows, int64(o.Frames)*int64(o.Rows)*int64(o.Columns))
	}
	return data, nil
}

// OverlayPlane returns the plane of o drawn on image frame f, counted from
// 0, as an alpha mask: 255 where a bit is set, 0 elsewhere. Its bounds are
// in image coordinates, the plane's top left at Origin less 1 and 1, so a
// plane larger than the image, or beside it, has bounds outside the image's;
// intersect them to draw it. The second result is false when o has no
// plane for that frame: a multi-frame overlay's frames start at FirstFrame
// (PS3.3 C.9.3.1.1). An embedded overlay is read from the bit of frame f's
// samples, decoded first when the pixel data is compressed, and its plane is
// only the part on the image, since only the image's samples carry its bits.
func (ds *Dataset) OverlayPlane(o Overlay, f int) (*image.Alpha, bool, error) {
	k, ok := o.PlaneFrame(f)
	if !ok || f < 0 {
		return nil, false, nil
	}
	rect := image.Rect(o.Origin[1]-1, o.Origin[0]-1, o.Origin[1]-1+o.Columns, o.Origin[0]-1+o.Rows)
	if !o.Embedded {
		data, err := ds.overlayPlaneBits(o)
		if err != nil {
			return nil, false, err
		}
		bits := UnpackFrameBits(data, k, o.Rows, o.Columns)
		if bits == nil {
			return nil, false, fmt.Errorf("dataset: overlay %04X has no frame %d", o.Group, k)
		}
		plane := image.NewAlpha(rect)
		for i, b := range bits {
			plane.Pix[i] = 255 * b
		}
		return plane, true, nil
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, false, err
	}
	if info.SamplesPerPixel != 1 || f >= info.NumberOfFrames {
		return nil, false, fmt.Errorf("dataset: embedded overlay %04X of frame %d of an image of %d frames of %d samples",
			o.Group, f, info.NumberOfFrames, info.SamplesPerPixel)
	}
	px, err := ds.pixelBytesForDecoding(info)
	if err != nil {
		return nil, false, err
	}
	if need := info.NumberOfFrames * info.Rows * info.Columns * info.BitsAllocated / 8; len(px) < need {
		return nil, false, fmt.Errorf("dataset: the pixel data holds %d bytes and the image needs %d", len(px), need)
	}
	// Only the image's own samples carry an embedded overlay's bits, so the
	// plane is the part of its rectangle on the image. Sized from the overlay
	// header alone, a 65535 by 65535 overlay on an image of two pixels took
	// 4 GB.
	plane := image.NewAlpha(rect.Intersect(image.Rect(0, 0, info.Columns, info.Rows)))
	for y := plane.Rect.Min.Y; y < plane.Rect.Max.Y; y++ {
		for x := plane.Rect.Min.X; x < plane.Rect.Max.X; x++ {
			i := (f*info.Rows+y)*info.Columns + x
			if rawSample(px, i, info)>>uint(o.BitPosition)&1 == 1 {
				plane.SetAlpha(x, y, color.Alpha{A: 255})
			}
		}
	}
	return plane, true, nil
}

// OverlayOptions say which overlay planes RenderFrame burns into the
// picture, and how.
type OverlayOptions struct {
	// Groups are the overlays drawn, by group (0x6000 to 0x601E); nil draws
	// every one. A group the image does not have is an error.
	Groups []uint16
	// Level is the gray level a set bit is drawn at, 255 (white) when nil,
	// as DCMTK's dcm2pnm draws in its Replace mode.
	Level *uint8
	// Color, when set, is the color a set bit is drawn in, and makes the
	// picture of a grayscale image an *image.NRGBA.
	Color *color.NRGBA
}

// renderOverlay is an overlay to burn in, with its Overlay Data read once.
type renderOverlay struct {
	o    Overlay
	data []byte
}

// readOverlays reads the overlays RenderOptions.Overlays asks for.
func (r *renderer) readOverlays() error {
	want := r.opts.Overlays
	if want == nil {
		return nil
	}
	all, err := r.ds.Overlays()
	if err != nil {
		return err
	}
	chosen := all
	if want.Groups != nil {
		chosen = nil
		for _, g := range want.Groups {
			found := false
			for _, o := range all {
				if o.Group == g {
					chosen, found = append(chosen, o), true
				}
			}
			if !found {
				return fmt.Errorf("render: overlay %04X was asked for and the image has none", g)
			}
		}
	}
	for _, o := range chosen {
		if o.Embedded {
			if r.info.SamplesPerPixel != 1 {
				return fmt.Errorf("render: embedded overlay %04X in an image of %d samples", o.Group, r.info.SamplesPerPixel)
			}
			r.overlays = append(r.overlays, renderOverlay{o: o})
			continue
		}
		data, err := r.ds.overlayPlaneBits(o)
		if err != nil {
			return fmt.Errorf("render: %w", err)
		}
		r.overlays = append(r.overlays, renderOverlay{o: o, data: data})
	}
	return nil
}

// burn draws the overlays of frame f over what p draws, on the picture as
// shown: after the Presentation LUT, the inversion and any color
// conversion, as PS3.4 N.2 draws overlays over the image. A set bit is
// drawn at OverlayOptions.Level, or in its Color, which makes a grayscale
// picture a color one.
func (r *renderer) burn(f int, p painter) painter {
	want := r.opts.Overlays
	if want == nil {
		return p
	}
	type plane struct {
		renderOverlay
		k int
	}
	var planes []plane
	for _, o := range r.overlays {
		if k, ok := o.o.PlaneFrame(f); ok {
			planes = append(planes, plane{o, k})
		}
	}
	if len(planes) == 0 && want.Color == nil {
		return p
	}
	level := uint8(255)
	if want.Level != nil {
		level = *want.Level
	}
	rows, columns := r.info.Rows, r.info.Columns
	set := func(i int) bool {
		pos := i - f*rows*columns
		y, x := pos/columns, pos%columns
		for _, pl := range planes {
			o := pl.o
			oy, ox := y-(o.Origin[0]-1), x-(o.Origin[1]-1)
			if oy < 0 || ox < 0 || oy >= o.Rows || ox >= o.Columns {
				continue
			}
			if o.Embedded {
				if rawSample(r.px, i-r.pxFirst, r.info)>>uint(o.BitPosition)&1 == 1 {
					return true
				}
				continue
			}
			bit := (pl.k*o.Rows+oy)*o.Columns + ox
			if pl.data[bit>>3]>>(bit&7)&1 == 1 {
				return true
			}
		}
		return false
	}
	if c := want.Color; c != nil {
		under := p
		var gray [1]byte
		return painter{gray: false, pixel: func(i int, out []byte) {
			if set(i) {
				out[0], out[1], out[2], out[3] = c.R, c.G, c.B, c.A
				return
			}
			if under.gray {
				under.pixel(i, gray[:])
				out[0], out[1], out[2], out[3] = gray[0], gray[0], gray[0], 255
				return
			}
			under.pixel(i, out)
		}}
	}
	return painter{gray: p.gray, pixel: func(i int, out []byte) {
		if set(i) {
			if p.gray {
				out[0] = level
			} else {
				out[0], out[1], out[2], out[3] = level, level, level, 255
			}
			return
		}
		p.pixel(i, out)
	}}
}
