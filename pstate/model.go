// Package pstate reads and writes DICOM Presentation State objects (PS3.3
// A.33): the instructions for how images are to be shown. A Grayscale
// Softcopy Presentation State (GSPS) holds the windowing, shutters, displayed
// area, flip and rotation and annotations of a grayscale image; a Color one
// (CSPS) the same for a color image with its ICC profile; a Pseudo-Color one a
// palette over a grayscale image.
//
// # Reading
//
// [Read] reads all of the presentation state IODs into one [PresentationState]:
// the grayscale, color and pseudo-color ones, and the Blending, Advanced
// Blending, XA/XRF Grayscale, Variable Modality LUT and Planar MPR ones with
// their extra modules typed. What
// the model does not cover is listed in [PresentationState.Unmodeled]. Every
// item that names the images it applies to does so as a list of
// [derive.InstanceRef]; an empty list means all the images the state refers to.
//
// # Writing
//
// [PresentationState.ToDataset] writes a grayscale, color or pseudo-color
// state for the images given as sources. It is strict about what each IOD
// allows: a grayscale state has no color and a color state no VOI LUT.
//
// # Rendering
//
// [Render] applies a state to one frame of an image: the Modality LUT, the
// mask subtraction, the VOI LUT and Presentation LUT or palette through the
// pipeline of [dataset.Dataset.RenderFrame], then the shutters, the activated
// overlays, the displayed area scaled by its Presentation Size Mode, the
// rotation and flip, and the annotations, which follow the view.
// [RenderBlend] draws a Blending or Advanced Blending state: the other
// series, registered and resampled onto the frame shown, blended with it.
// [RenderMPR] draws the plane of a Grayscale Planar MPR state through its
// input volume.
// [Find],
// [PresentationState.Applies] and [PresentationState.Frames] say which states
// are for which images and frames.
//
// # Coordinates
//
// Graphic and text coordinates in PIXEL units are in the image's pixel grid
// with (0, 0) at the top left corner of the top left pixel and (1, 1) at its
// bottom right corner (PS3.3 Table C.10-5), so the center of the top left
// pixel is (0.5, 0.5) and the point drawn on the pixel at column c and row r,
// counted from 0, is (c+0.5, r+0.5). MATRIX units are the same grid over a
// tiled image's Total Pixel Matrix. Displayed Area corners and shutter edges
// are pixel numbers counted from 1, both inclusive.
package pstate

import (
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
)

// The SOP classes of the presentation states read.
const (
	GrayscaleSOPClass         = "1.2.840.10008.5.1.4.1.1.11.1"
	ColorSOPClass             = "1.2.840.10008.5.1.4.1.1.11.2"
	PseudoColorSOPClass       = "1.2.840.10008.5.1.4.1.1.11.3"
	BlendingSOPClass          = "1.2.840.10008.5.1.4.1.1.11.4"
	XAXRFSOPClass             = "1.2.840.10008.5.1.4.1.1.11.5"
	VariableModalityLUTSOPCls = "1.2.840.10008.5.1.4.1.1.11.12"
	AdvancedBlendingSOPClass  = "1.2.840.10008.5.1.4.1.1.11.8"
	// The Planar MPR Volumetric Presentation States (PS3.3 A.80.1).
	GrayscalePlanarMPRSOPClass   = "1.2.840.10008.5.1.4.1.1.11.6"
	CompositingPlanarMPRSOPClass = "1.2.840.10008.5.1.4.1.1.11.7"
)

// Kind is which presentation state IOD an object is.
type Kind int

// The kinds.
const (
	Grayscale Kind = iota + 1
	Color
	PseudoColor
	Blending
	XAXRF
	VariableModalityLUT
	// AdvancedBlending is the Advanced Blending Presentation State (PS3.3
	// A.33.7): any number of series blended, as RenderBlend draws them.
	AdvancedBlending
	// GrayscalePlanarMPR and CompositingPlanarMPR are the Planar MPR
	// Volumetric Presentation States (PS3.3 A.80.1): a plane through a
	// volume, as RenderMPR draws it.
	GrayscalePlanarMPR
	CompositingPlanarMPR
)

// String is the IOD's name.
func (k Kind) String() string {
	switch k {
	case Grayscale:
		return "Grayscale Softcopy Presentation State"
	case Color:
		return "Color Softcopy Presentation State"
	case PseudoColor:
		return "Pseudo-Color Softcopy Presentation State"
	case Blending:
		return "Blending Softcopy Presentation State"
	case XAXRF:
		return "XA/XRF Grayscale Softcopy Presentation State"
	case VariableModalityLUT:
		return "Variable Modality LUT Softcopy Presentation State"
	case AdvancedBlending:
		return "Advanced Blending Presentation State"
	case GrayscalePlanarMPR:
		return "Grayscale Planar MPR Volumetric Presentation State"
	case CompositingPlanarMPR:
		return "Compositing Planar MPR Volumetric Presentation State"
	}
	return "unknown presentation state"
}

// SOPClassUID is the SOP Class of the kind, "" for none.
func (k Kind) SOPClassUID() string {
	switch k {
	case Grayscale:
		return GrayscaleSOPClass
	case Color:
		return ColorSOPClass
	case PseudoColor:
		return PseudoColorSOPClass
	case Blending:
		return BlendingSOPClass
	case XAXRF:
		return XAXRFSOPClass
	case VariableModalityLUT:
		return VariableModalityLUTSOPCls
	case AdvancedBlending:
		return AdvancedBlendingSOPClass
	case GrayscalePlanarMPR:
		return GrayscalePlanarMPRSOPClass
	case CompositingPlanarMPR:
		return CompositingPlanarMPRSOPClass
	}
	return ""
}

// kindOf is the kind of a SOP class, 0 for none.
func kindOf(uid string) Kind {
	for k := Grayscale; k <= CompositingPlanarMPR; k++ {
		if k.SOPClassUID() == uid {
			return k
		}
	}
	return 0
}

// LUT is a lookup table as the Code Sequence items of C.11 hold it: a descriptor
// and the entries.
type LUT struct {
	// FirstMapped is the input value the first entry is for.
	FirstMapped int
	// Bits is the number of bits of an entry, 1 to 16.
	Bits        int
	Explanation string
	// Type is the Modality LUT Type of a Modality LUT, "" otherwise.
	Type string
	// Data are the entries. A table of 65536 entries has 0 in its descriptor.
	Data []uint16
}

// ModalityLUT maps stored values to the values the VOI LUT takes (PS3.3 C.11.1):
// by a rescale line or by a table.
type ModalityLUT struct {
	// Rescale is true when Slope and Intercept are given.
	Rescale          bool
	Slope, Intercept float64
	Type             string
	LUT              *LUT
}

// Window is a window center and width, with how it is applied.
type Window struct {
	Center, Width float64
	// Function is LINEAR, LINEAR_EXACT or SIGMOID; "" is LINEAR.
	Function    string
	Explanation string
}

// VOI is one item of the Softcopy VOI LUT Sequence: a window or a table for the
// images (and frames) it names.
type VOI struct {
	// Applies are the images the item is for; empty is every image the state
	// refers to.
	Applies []derive.InstanceRef
	// Window is the item's first window, nil when it has a table instead.
	Window *Window
	// LUT is the VOI LUT, nil when the item has a window.
	LUT *LUT
}

// PresentationLUT is the Softcopy Presentation LUT: a shape or a table.
type PresentationLUT struct {
	// Shape is IDENTITY or INVERSE, empty when LUT is given.
	Shape string
	LUT   *LUT
}

// Bitmap is the bitmap of a bitmap shutter: rows of bits, true where the image
// is shown.
type Bitmap struct {
	Rows, Columns int
	// Bits has Rows*Columns entries, row by row.
	Bits []bool
}

// Circle is a circular shutter: its center as (column, row) and its radius in
// pixels. PS3.3 C.7.6.11 gives the center as (row, column); this is the reverse.
type Circle struct {
	Center [2]int
	Radius int
}

// Shutter is a display shutter (PS3.3 C.7.6.11): the part of the image outside
// it is shown as Value. One shutter may combine shapes.
type Shutter struct {
	// Rect is (left, right, upper, lower) edges as pixel numbers counted from
	// 1, inclusive.
	Rect *[4]int
	// Circle is a circular shutter.
	Circle *Circle
	// Polygon are the vertices as (column, row), pixel numbers from 1, in
	// order; the polygon is closed.
	Polygon [][2]int
	// Bitmap is a bitmap shutter, written as an overlay group.
	Bitmap *Bitmap
	// Value is the Shutter Presentation Value, the gray the outside is shown
	// as, 0 to 65535 (0 is black, 65535 white), nil for black. Every kind
	// holds it (PS3.3 Table C.11.12-1, Type 1C wherever a shutter is).
	Value *uint16
	// CIELab is the color the outside is shown as on a color display, held by
	// every kind but Grayscale (Table C.11.12-1: Type 1C when the SOP Class is
	// not Grayscale Softcopy Presentation State), nil for black (L* 0, a* and
	// b* 0x8080). A Grayscale state refuses it.
	CIELab *[3]uint16
}

// DisplayedArea is one item of the Displayed Area Selection Sequence (PS3.3
// C.10.4).
type DisplayedArea struct {
	Applies []derive.InstanceRef
	// TLHC and BRHC are the top left and bottom right pixels of the area as
	// (column, row) numbers counted from 1, both inclusive.
	TLHC, BRHC [2]int
	// Mode is SCALE TO FIT, TRUE SIZE or MAGNIFY.
	Mode string
	// PixelSpacing is the Presentation Pixel Spacing (row, column) in
	// millimeters, for TRUE SIZE or an image with none of its own.
	PixelSpacing *[2]float64
	// AspectRatio is the Presentation Pixel Aspect Ratio (row, column), when
	// there is no spacing.
	AspectRatio *[2]int
	// Magnification is the Presentation Pixel Magnification Ratio of MAGNIFY.
	Magnification float64
}

// Layer is a graphic layer (PS3.3 C.10.7). The Recommended Display Grayscale
// Value and CIELab Value are both Type 3 (Table C.10-7), so either or both are
// written in a state of any kind.
type Layer struct {
	Name        string
	Order       int
	Gray        *uint16
	CIELab      *[3]uint16
	Description string
}

// Text is a text object of the Graphic Annotation module (PS3.3 C.10.5): a
// bounding box, an anchor point, or both.
type Text struct {
	Layer   string
	Applies []derive.InstanceRef
	// Units are PIXEL, DISPLAY or MATRIX, those of the box and the anchor.
	BoxUnits, AnchorUnits string
	// Box is (left, top, right, bottom) of the bounding box, as the pair of
	// corners (column, row) twice.
	Box           *[4]float32
	Anchor        *[2]float32
	AnchorVisible bool
	Value         string
	// Justify is LEFT, RIGHT or CENTER, for a box.
	Justify string
}

// Graphic is a graphic object of the Graphic Annotation module.
type Graphic struct {
	Layer   string
	Applies []derive.InstanceRef
	// Units are PIXEL or DISPLAY.
	Units string
	// Type is POINT, POLYLINE, INTERPOLATED, CIRCLE or ELLIPSE.
	Type string
	// Points are (column, row) pairs, the 32-bit floats stored.
	Points [][2]float32
	Filled bool
}

// Palette is the Palette Color Lookup Table of a pseudo-color state: one table
// for each of red, green and blue. Segmented tables are read expanded.
type Palette struct {
	Red, Green, Blue LUT
}

// BlendInput is one input of a blending state.
type BlendInput struct {
	// Position is SUPERIMPOSED or UNDERLYING.
	Position string
	StudyUID string
	// References are the images blended.
	References  []derive.InstanceRef
	ModalityLUT *ModalityLUT
	VOIs        []VOI
}

// BlendingDetails is what a blending state adds: the inputs, and how opaque the
// superimposed one is.
type BlendingDetails struct {
	Inputs          []BlendInput
	RelativeOpacity float64
	// Registrations are the Spatial Registration instances that put the inputs
	// in one frame, as Referenced SOP Sequence items.
	Registrations []derive.InstanceRef
}

// AdvancedInput is one item of the Advanced Blending Sequence (PS3.3
// C.11.33): a series, or the images of it named, and how it is made RGB
// before it is blended.
type AdvancedInput struct {
	// Number is Blending Input Number (0070,1B02), how the Blending Display
	// Sequence names the input.
	Number              int
	StudyUID, SeriesUID string
	// References are the images of the series blended; empty is all of
	// them.
	References []derive.InstanceRef
	// Registration is the Spatial Registration the input is put in the
	// state's Frame of Reference by, nil for none.
	Registration *derive.InstanceRef
	VOIs         []VOI
	// Palette colors a grayscale input; nil makes it gray, R = G = B.
	Palette *Palette
	// Thresholds are the Threshold Sequence (0070,1B11): a pixel no item
	// shows is a padding pixel.
	Thresholds []Threshold
	// TimeSeries is Time Series Blending (0070,1B07) TRUE.
	TimeSeries bool
	// GeometryForDisplay is Geometry for Display (0070,1B08) TRUE: the
	// blend is drawn on this input's grid.
	GeometryForDisplay bool
}

// Threshold is one item of a Threshold Sequence (PS3.3 C.11.33.1.2).
type Threshold struct {
	// Type is RANGE_INCL, RANGE_EXCL, GREATER_OR_EQUAL, LESS_OR_EQUAL,
	// GREATER_THAN or LESS_THAN.
	Type string
	// Values are the Threshold Values: two for a RANGE type, low then
	// high, one for the others.
	Values []float64
}

// BlendStep is one item of the Blending Display Sequence (PS3.3 C.11.34):
// inputs blended into one picture.
type BlendStep struct {
	// Mode is FOREGROUND or EQUAL.
	Mode string
	// Inputs are the Blending Input Numbers blended, in order: for
	// FOREGROUND the first is weighted by RelativeOpacity and the second
	// by 1 - RelativeOpacity.
	Inputs          []int
	RelativeOpacity float64
	// Output is the Blending Input Number later steps name the result by, 0
	// for the step whose result is shown.
	Output int
}

// AdvancedBlendingDetails is what an Advanced Blending state adds.
type AdvancedBlendingDetails struct {
	Inputs []AdvancedInput
	Steps  []BlendStep
	// FrameOfReferenceUID is the state's Frame of Reference (0020,0052),
	// the one its inputs are registered into.
	FrameOfReferenceUID string
}

// VolumeInput is one input of a volumetric presentation state (PS3.3
// C.11.23): an item of the Volumetric Presentation State Input Sequence
// with the input set it names.
type VolumeInput struct {
	// Number is Volumetric Presentation Input Number (0070,1207).
	Number int
	// StudyUID and SeriesUID are those of the images, as the Common
	// Instance Reference module names them; "" when it does not.
	StudyUID, SeriesUID string
	// References are the images of the input set: the Referenced Image
	// Sequence of its Volumetric Presentation Input Set Sequence item.
	References []derive.InstanceRef
	// Registration is the Spatial Registration that puts the input in the
	// state's Frame of Reference, nil for none.
	Registration *derive.InstanceRef
	// VOI is the input's window or VOI LUT, nil for the images' own.
	VOI *VOI
	// Crop is Crop (0070,1204) YES; RenderingMethod is Rendering Method
	// (0070,120D), for a slab.
	Crop            bool
	RenderingMethod string
	// InputType is the input set's Presentation Input Type (0070,1202):
	// VOLUME, or another the standard defines, such as SURFACE.
	InputType string
}

// PlanarMPRDetails is what a Planar MPR Volumetric Presentation State adds
// (PS3.3 C.11.23, C.11.26, C.11.27).
type PlanarMPRDetails struct {
	Inputs []VolumeInput
	// FrameOfReferenceUID is the state's, the Volumetric Presentation
	// State Reference Coordinate System its geometry is in.
	FrameOfReferenceUID string
	// GlobalCrop is Global Crop (0070,120B) YES.
	GlobalCrop bool
	// Style is Multi-Planar Reconstruction Style (0070,1501), PLANAR;
	// ThicknessType is MPR Thickness Type (0070,1502), THIN or SLAB, and
	// SlabThickness MPR Slab Thickness (0070,1503) in millimeters.
	Style, ThicknessType string
	SlabThickness        float64
	// TopLeft is MPR Top Left Hand Corner (0070,1505); WidthDirection and
	// HeightDirection the directions of the view's top row and left column
	// (0070,1507), (0070,1511); Width and Height the view's size in
	// millimeters (0070,1508), (0070,1512).
	TopLeft, WidthDirection, HeightDirection [3]float64
	Width, Height                            float64
	// PixelPresentation is Pixel Presentation (0008,9205), MONOCHROME or
	// TRUE_COLOR; PresentationLUTShape is IDENTITY or INVERSE.
	PixelPresentation, PresentationLUTShape string
}

// FrameShutter is a shutter of an XA/XRF state for some images or frames.
type FrameShutter struct {
	Applies []derive.InstanceRef
	Shutter Shutter
}

// Mask is one item of the XA/XRF mask subtraction: how frames of the images it
// names are subtracted.
type Mask struct {
	Applies    []derive.InstanceRef
	Operation  string // AVG_SUB, TID, NONE ...
	FrameRange []int  // Applicable Frame Range
	MaskFrames []int  // Mask Frame Numbers
	// ContrastAveraging is Contrast Frame Averaging (0028,6112), 0 when
	// absent.
	ContrastAveraging int
	// TIDOffset is TID Offset (0028,6120); Read gives 1 for an empty one,
	// as C.11.19 says.
	TIDOffset int
	// PixelShifts is the Pixel Shift Sequence (0028,9501): the shift of
	// the mask for ranges of contrast frames.
	PixelShifts []PixelShift
	// IntensityLUTs is the Pixel Intensity Relationship LUT Sequence
	// (0028,9422): tables that take the stored values of the frames they
	// name into logarithmic space, where the mask is subtracted (PS3.4
	// N.2.5.1). Render puts a frame one names through it in place of the
	// Modality LUT.
	IntensityLUTs []IntensityLUT
}

// IntensityLUT is one item of a Pixel Intensity Relationship LUT Sequence
// (PS3.3 C.11.19).
type IntensityLUT struct {
	// FrameRange is LUT Frame Range (0028,9507): pairs of a first and a
	// last frame, from 1, inclusive.
	FrameRange []int
	// Function is LUT Function (0028,9474), TO_LOG.
	Function string
	// LUT is the table; nil when the item has none Read could use.
	LUT *LUT
}

// PixelShift is one item of a Pixel Shift Sequence (PS3.3 C.11.19): the
// shifts of the mask for the contrast frames of FrameRange (pairs of first
// and last frame, from 1, inclusive).
type PixelShift struct {
	FrameRange []int
	// Regions are the Region Pixel Shift Sequence items in order: where
	// regions overlap the last one that holds a pixel shifts it.
	Regions []dataset.MaskShiftRegion
}

// OverlayActivation is an overlay a state shows (PS3.3 C.11.7): group
// 60xx of the image, or of the state when the state holds the plane, drawn
// on the layer Overlay Activation Layer (60xx,1001) names, in that layer's
// color.
type OverlayActivation struct {
	// Group is the overlay's group, 0x6000 to 0x601E, even.
	Group uint16
	// Layer is the graphic layer it is drawn on.
	Layer string
	// Plane is the plane when the state holds it (an Overlay Plane module
	// of the state, C.9.2), its first frame only; nil for the image's own.
	Plane *Bitmap
	// Origin is the Overlay Origin (row, column) of Plane, 1 and 1 for the
	// image's top left pixel.
	Origin [2]int
}

// VariableModality is a Modality LUT for some images, of a Variable Modality
// LUT state.
type VariableModality struct {
	Applies     []derive.InstanceRef
	ModalityLUT ModalityLUT
}

// PresentationState is a presentation state of any kind.
type PresentationState struct {
	Kind Kind
	// SOPClassUID and SOPInstanceUID are those of the object read; ToDataset
	// sets them.
	SOPClassUID, SOPInstanceUID string

	// Label is the Content Label (CS: uppercase letters, digits, space and
	// underscore); Description, Creator and Date and Time are the others of the
	// Presentation State Identification module. Date is YYYYMMDD and Time
	// HHMMSS as stored; ToDataset takes the clock when empty.
	Label, Description, Creator string
	Date, Time                  string

	// References are the images the state is for, series by series, with the
	// frames where it is not all of an image. At least one is required.
	References []derive.InstanceRef

	ModalityLUT     *ModalityLUT
	VOIs            []VOI
	PresentationLUT *PresentationLUT
	Shutter         *Shutter
	// DisplayedAreas are the areas shown; ToDataset writes, when there are
	// none, each image whole, one area for each size and pixel shape among
	// the images. An area with no PixelSpacing or AspectRatio is written with
	// the aspect of the pixels of the first image it applies to.
	DisplayedAreas []DisplayedArea
	// Rotation is Image Rotation: 0, 90, 180 or 270 degrees clockwise; Flip is
	// Image Horizontal Flip. The rotation is made first, then the flip.
	Rotation int
	Flip     bool
	// HasTransform says the state gives the Spatial Transformation module
	// (read), and that ToDataset writes it; it is also taken as true when
	// Rotation or Flip is set.
	HasTransform bool

	Layers   []Layer
	Texts    []Text
	Graphics []Graphic

	// ICCProfile is the profile of a color or pseudo-color state; ToDataset
	// embeds sRGB when it is empty for those kinds.
	ICCProfile []byte
	// Palette is the pseudo-color palette.
	Palette *Palette

	// Overlays are the overlays the state shows (Overlay Activation,
	// C.11.7). An overlay of the image that the state does not activate is
	// not shown.
	Overlays []OverlayActivation

	// Read-only parts of the other kinds.
	Blending         *BlendingDetails
	AdvancedBlending *AdvancedBlendingDetails
	PlanarMPR        *PlanarMPRDetails
	FrameShutters    []FrameShutter
	Masks            []Mask
	VariableModality []VariableModality

	// Unmodeled are the top-level attributes of the object the model does not
	// cover, in tag order. Patient, study, series and equipment attributes are
	// not among them.
	Unmodeled []tag.Tag
}
