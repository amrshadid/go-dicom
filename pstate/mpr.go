package pstate

import (
	"errors"
	"fmt"
	"image"
	"math"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/volume"
)

// RenderMPR draws a Grayscale Planar MPR Volumetric Presentation State
// (PS3.3 A.80.1): the THIN plane through its input volume that the
// Multi-Planar Reconstruction Geometry module (C.11.26) describes. src
// gives the input's series, as it does to RenderBlend.
//
// The view is the rectangle of MPR View Width by MPR View Height
// millimeters whose upper left hand corner is MPR Top Left Hand Corner, its
// top row along MPR View Width Direction and its left column along MPR
// View Height Direction, in the state's Frame of Reference. C.11.26 does
// not say how many pixels it is drawn in; that is our choice: pixels as
// fine as the finest Pixel Spacing of the input's first image, or, when
// RenderOptions.Width and Height are given, as many as fit that box with
// square pixels. The pixels tile the rectangle, their centers half a pixel
// in from its edges.
//
// The input is put in the state's Frame of Reference as RenderBlend puts
// an input in the grid's: the same Frame of Reference, or the Spatial
// Registration its input set references. Only the slices the plane passes
// through are read, at most RenderOptions.MaxVoxels voxels, through the
// input's Modality LUT and the input's VOI LUT or else the images' own,
// taken at 8 bits as RenderFrame draws them, and they are resampled
// trilinearly at the centers of the view's pixels ([volume.Resample]). The
// Presentation LUT Shape INVERSE inverts the result. A pixel outside the
// volume is black.
//
// Refused, each by its clause: a slab (MPR Thickness Type SLAB, drawn by a
// Rendering Method, C.11.23, C.11.26), a reconstruction style other than
// PLANAR (C.11.26), cropping (C.11.24), a Compositing Planar MPR state or
// TRUE_COLOR presentation, whose components are classified into RGBA and
// composited (C.11.27, PS3.4 FF.2), more than one input, an input that is
// not a VOLUME (a SURFACE, C.11.23), and directions that are not two
// perpendicular unit vectors. The Volume Rendering states (A.80.2) are not
// read. Volumetric and graphic annotations are not drawn.
func RenderMPR(ps *PresentationState, src BlendSource, opts RenderOptions) (*image.RGBA, error) {
	if ps == nil || src == nil {
		return nil, errors.New("pstate: no presentation state or source")
	}
	m := ps.PlanarMPR
	if (ps.Kind != GrayscalePlanarMPR && ps.Kind != CompositingPlanarMPR) || m == nil {
		return nil, fmt.Errorf("pstate: a %s is not a Planar MPR state", ps.Kind)
	}
	if err := m.drawable(ps.Kind); err != nil {
		return nil, err
	}
	in := m.Inputs[0]
	if in.SeriesUID == "" {
		return nil, fmt.Errorf("pstate: the Common Instance Reference module names no series for the images of input %d (PS3.3 C.12.2)", in.Number)
	}
	bi := blendInput{number: in.Number, name: fmt.Sprintf("input %d", in.Number), study: in.StudyUID, series: in.SeriesUID,
		refs: in.References, grayscale: true}
	if in.VOI != nil {
		bi.vois = []VOI{*in.VOI}
	}
	if in.Registration != nil {
		bi.registrations = []derive.InstanceRef{*in.Registration}
	}
	limit := opts.MaxVoxels
	if limit <= 0 {
		limit = maxRenderPixels
	}
	b := &blender{plan: &plan{inputs: []blendInput{bi}, display: -1, common: m.FrameOfReferenceUID}, src: src,
		warn: opts.Warn, limit: min(limit, int64(math.MaxInt/4)), frameOfRef: m.FrameOfReferenceUID,
		registrations: map[string]*loadedRegistration{}}
	if b.warn == nil {
		b.warn = func(string) {}
	}
	input := &b.plan.inputs[0]
	headers, err := b.headers(input)
	if err != nil {
		return nil, err
	}
	if err := b.view(m, headers, &opts); err != nil {
		return nil, err
	}
	l, err := b.resampledFrom(input, headers)
	if err != nil {
		return nil, err
	}
	if m.PresentationLUTShape == "INVERSE" {
		for i, pad := range l.pad {
			for c := 3 * i; c < 3*i+3 && !pad; c++ {
				l.rgb[c] = 1 - l.rgb[c]
			}
		}
	}
	return l.picture(b.rows, b.columns), nil
}

// drawable refuses, by its clause, what RenderMPR does not draw.
func (m *PlanarMPRDetails) drawable(kind Kind) error {
	switch {
	case kind == CompositingPlanarMPR || m.PixelPresentation == "TRUE_COLOR":
		return errors.New("pstate: a Compositing Planar MPR state or TRUE_COLOR presentation is not drawn: " +
			"its inputs are classified into RGBA and composited (PS3.3 C.11.27, PS3.4 FF.2)")
	case m.Style != "PLANAR":
		return fmt.Errorf("pstate: a Multi-Planar Reconstruction Style of %q; PLANAR is drawn (PS3.3 C.11.26)", m.Style)
	case m.ThicknessType != "THIN":
		return fmt.Errorf("pstate: an MPR Thickness Type of %q is not drawn: a SLAB is rendered through its thickness by "+
			"a Rendering Method (PS3.3 C.11.23, C.11.26); a THIN plane is drawn", m.ThicknessType)
	case m.GlobalCrop:
		return errors.New("pstate: Global Crop is not applied (PS3.3 C.11.24)")
	case len(m.Inputs) != 1:
		return fmt.Errorf("pstate: a Grayscale Planar MPR state of %d inputs; one is drawn (PS3.3 C.11.23)", len(m.Inputs))
	case m.Inputs[0].InputType != "" && m.Inputs[0].InputType != "VOLUME":
		return fmt.Errorf("pstate: an input of Presentation Input Type %q is not drawn; a VOLUME is (PS3.3 C.11.23)", m.Inputs[0].InputType)
	case m.Inputs[0].Crop:
		return errors.New("pstate: Crop of the input is not applied (PS3.3 C.11.24)")
	case m.FrameOfReferenceUID == "":
		return errors.New("pstate: the state has no Frame of Reference UID, which its geometry is in (PS3.3 A.80.1)")
	case !(m.Width > 0 && m.Height > 0):
		return fmt.Errorf("pstate: an MPR view of %g by %g millimeters (PS3.3 C.11.26)", m.Width, m.Height)
	}
	switch m.PresentationLUTShape {
	case "", "IDENTITY", "INVERSE":
	default:
		return fmt.Errorf("pstate: a Presentation LUT Shape of %q; it is IDENTITY or INVERSE (PS3.3 C.11.27)", m.PresentationLUTShape)
	}
	w, h := m.WidthDirection, m.HeightDirection
	dot := func(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	if math.Abs(dot(w, w)-1) > 1e-3 || math.Abs(dot(h, h)-1) > 1e-3 || math.Abs(dot(w, h)) > 1e-3 {
		return fmt.Errorf("pstate: the MPR View Width Direction %v and Height Direction %v are not two perpendicular unit vectors (PS3.3 C.11.26)", w, h)
	}
	return nil
}

// view makes the grid of the MPR view: how many pixels, and where their
// centers are.
func (b *blender) view(m *PlanarMPRDetails, headers []*dataset.Dataset, opts *RenderOptions) error {
	var step float64
	if opts.Width > 0 && opts.Height > 0 {
		step = math.Max(m.Width/float64(opts.Width), m.Height/float64(opts.Height))
	} else {
		plane, err := volume.PlaneOf(headers[0], 0)
		if err != nil {
			return fmt.Errorf("pstate: the first image of the input: %w", err)
		}
		step = math.Min(plane.PixelSpacing[0], plane.PixelSpacing[1])
	}
	columns, rows := math.Max(1, math.Round(m.Width/step)), math.Max(1, math.Round(m.Height/step))
	if n := columns * rows; !(n <= float64(b.limit)) {
		return fmt.Errorf("pstate: the MPR view is %.0f by %.0f pixels, more than %d", columns, rows, b.limit)
	}
	b.rows, b.columns = int(rows), int(columns)
	across, down := m.Width/columns, m.Height/rows
	w, h := m.WidthDirection, m.HeightDirection
	var origin [3]float64
	for k := range origin {
		origin[k] = m.TopLeft[k] + across/2*w[k] + down/2*h[k]
	}
	var err error
	b.target, err = volume.Orthogonal(origin, [6]float64{w[0], w[1], w[2], h[0], h[1], h[2]}, [2]float64{down, across}, 1, 1, b.rows, b.columns)
	if err != nil {
		return fmt.Errorf("pstate: the MPR view: %w", err)
	}
	return nil
}
