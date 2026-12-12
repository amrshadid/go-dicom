package pstate_test

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/pstate"
)

// The oracle of RenderMPR is the linear ramp of the blending tests: the
// plane's pixel centers are worked out here from the geometry module's
// numbers as C.11.26 describes the view, and each pixel must be the ramp
// there, rounded, since trilinear interpolation reads a linear function
// exactly.

// mprState is a Grayscale Planar MPR state of one input, the series given,
// windowed so that 0 to 255 stored is 0 to 255 shown.
func mprState(t *testing.T, input []*dataset.Dataset, top, across, down [3]float64, width, height float64) *pstate.PresentationState {
	t.Helper()
	r := refs(t, input)
	return &pstate.PresentationState{
		Kind: pstate.GrayscalePlanarMPR,
		PlanarMPR: &pstate.PlanarMPRDetails{
			Inputs: []pstate.VolumeInput{{Number: 1, StudyUID: r[0].StudyUID, SeriesUID: r[0].SeriesUID, References: r,
				VOI: &identityVOI[0]}},
			FrameOfReferenceUID: "1.2.3.99", Style: "PLANAR", ThicknessType: "THIN",
			TopLeft: top, WidthDirection: across, HeightDirection: down, Width: width, Height: height,
			PixelPresentation: "MONOCHROME",
		},
	}
}

// expectMPR checks the picture against the ramp at the centers of a view of
// columns by rows pixels tiling the rectangle, at q = to(p) in the input's
// Frame of Reference; black outside the volume. A ramp within a thousandth
// of a half may round either way.
func expectMPR(t *testing.T, name string, pic *image.RGBA, m *pstate.PlanarMPRDetails, columns, rows int, invert bool,
	to func(p [3]float64) [3]float64) {
	t.Helper()
	if pic.Bounds().Dx() != columns || pic.Bounds().Dy() != rows {
		t.Fatalf("%s: %v, want %d by %d", name, pic.Bounds(), columns, rows)
	}
	across, down := m.Width/float64(columns), m.Height/float64(rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < columns; c++ {
			var p [3]float64
			for k := range p {
				p[k] = m.TopLeft[k] + (float64(c)+0.5)*across*m.WidthDirection[k] + (float64(r)+0.5)*down*m.HeightDirection[k]
			}
			q := to(p)
			got := pic.RGBAAt(c, r)
			if got.R != got.G || got.G != got.B {
				t.Errorf("%s: pixel (%d, %d) is %v, not gray", name, c, r, got)
				continue
			}
			inside := q[0] >= 0 && q[0] <= 7 && q[1] >= 0 && q[1] <= 7 && q[2] >= 0 && q[2] <= 5
			if !inside {
				if got.R != 0 {
					t.Errorf("%s: pixel (%d, %d) at %v is outside the volume and %d, not black", name, c, r, q, got.R)
				}
				continue
			}
			v := ramp(q)
			want := []float64{math.Round(v)}
			if f := v - math.Floor(v); math.Abs(f-0.5) < 1e-3 {
				want = []float64{math.Floor(v), math.Ceil(v)}
			}
			ok := false
			for _, w := range want {
				if invert {
					w = 255 - w
				}
				ok = ok || float64(got.R) == w
			}
			if !ok {
				t.Errorf("%s: pixel (%d, %d) at %v is %d, the ramp there is %g", name, c, r, q, got.R, v)
			}
		}
	}
}

// TestPlanarMPRAgainstTheRamp: planes through the 8 by 8 by 6 ramp volume,
// between its voxels, oblique, partly outside it, inverted, at the input's
// own pixel spacing and fitted to a box.
func TestPlanarMPRAgainstTheRamp(t *testing.T) {
	vol := series(t, testseries.Spec{UIDBase: "1.2.3.40", Rows: 8, Columns: 8, Slices: 6, PixelSpacing: 1, Gap: 1}, "1.2.3.99", ramp)
	src := source(vol)
	same := func(p [3]float64) [3]float64 { return p }
	x, y, minusZ := [3]float64{1, 0, 0}, [3]float64{0, 1, 0}, [3]float64{0, 0, -1}
	for _, c := range []struct {
		name              string
		top, across, down [3]float64
		width, height     float64
		box               [2]int
		columns, rows     int
		invert            bool
	}{
		// Half a millimeter a pixel to fit 4 by 4 pixels: centers between voxels.
		{"between voxels, fitted", [3]float64{1.25, 2, 2.25}, x, y, 2, 2, [2]int{4, 4}, 4, 4, false},
		// The input's own spacing, 1 mm: 3 by 2 pixels.
		{"the input's spacing", [3]float64{0.5, 1.5, 3.5}, x, y, 3, 2, [2]int{}, 3, 2, false},
		{"oblique", [3]float64{1, 1, 4.5}, [3]float64{0.6, 0.8, 0}, minusZ, 5, 3, [2]int{10, 6}, 10, 6, false},
		{"partly outside", [3]float64{5, 5, 2}, x, y, 4, 4, [2]int{}, 4, 4, false},
		{"inverted", [3]float64{1.25, 2, 2.25}, x, y, 2, 2, [2]int{4, 4}, 4, 4, true},
	} {
		p := mprState(t, vol, c.top, c.across, c.down, c.width, c.height)
		if c.invert {
			p.PlanarMPR.PresentationLUTShape = "INVERSE"
		}
		pic, err := pstate.RenderMPR(p, src, pstate.RenderOptions{Width: c.box[0], Height: c.box[1]})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		expectMPR(t, c.name, pic, p.PlanarMPR, c.columns, c.rows, c.invert, same)
	}
}

// TestPlanarMPRRegistered: the input is in Frame of Reference B, which the
// Spatial Registration of TestBlendRegistration takes to the state's, A:
// the pixel at a shows the ramp at b = (a_y + 3, 10 - a_x, a_z - 0.5).
func TestPlanarMPRRegistered(t *testing.T) {
	vol := series(t, testseries.Spec{UIDBase: "1.2.3.40", Rows: 8, Columns: 8, Slices: 6, PixelSpacing: 1, Gap: 1}, "1.2.3.98", ramp)
	reg := spatialRegistration(t, "1.2.3.60", "1.2.3.99", "1.2.3.98", [16]float64{0, -1, 0, 10, 1, 0, 0, -3, 0, 0, 1, 0.5, 0, 0, 0, 1})
	p := mprState(t, vol, [3]float64{4, -2, 3.25}, [3]float64{1, 0, 0}, [3]float64{0, 1, 0}, 4, 4)
	p.PlanarMPR.Inputs[0].Registration = &derive.InstanceRef{SOPClassUID: "1.2.840.10008.5.1.4.1.1.66.1", SOPInstanceUID: "1.2.3.60"}
	pic, err := pstate.RenderMPR(p, source(vol, []*dataset.Dataset{reg}), pstate.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	expectMPR(t, "registered", pic, p.PlanarMPR, 4, 4, false, func(a [3]float64) [3]float64 {
		return [3]float64{a[1] + 3, 10 - a[0], a[2] - 0.5}
	})

	p.PlanarMPR.Inputs[0].Registration = nil
	if _, err := pstate.RenderMPR(p, source(vol), pstate.RenderOptions{}); err == nil || !strings.Contains(err.Error(), "no Spatial Registration") {
		t.Errorf("another Frame of Reference and no registration: %v", err)
	}
}

// TestPlanarMPRRefusals: what RenderMPR does not draw is refused, each by
// its clause, before anything is read.
func TestPlanarMPRRefusals(t *testing.T) {
	vol := series(t, testseries.Spec{UIDBase: "1.2.3.40", Rows: 8, Columns: 8, Slices: 6, PixelSpacing: 1, Gap: 1}, "1.2.3.99", ramp)
	for name, c := range map[string]struct {
		mutate func(p *pstate.PresentationState)
		says   string
	}{
		"a slab":      {func(p *pstate.PresentationState) { p.PlanarMPR.ThicknessType = "SLAB"; p.PlanarMPR.SlabThickness = 5 }, "C.11.26"},
		"a style":     {func(p *pstate.PresentationState) { p.PlanarMPR.Style = "CURVED" }, "Multi-Planar Reconstruction Style"},
		"compositing": {func(p *pstate.PresentationState) { p.Kind = pstate.CompositingPlanarMPR }, "FF.2"},
		"true color":  {func(p *pstate.PresentationState) { p.PlanarMPR.PixelPresentation = "TRUE_COLOR" }, "C.11.27"},
		"global crop": {func(p *pstate.PresentationState) { p.PlanarMPR.GlobalCrop = true }, "C.11.24"},
		"a surface":   {func(p *pstate.PresentationState) { p.PlanarMPR.Inputs[0].InputType = "SURFACE" }, "C.11.23"},
		"input crop":  {func(p *pstate.PresentationState) { p.PlanarMPR.Inputs[0].Crop = true }, "C.11.24"},
		"two inputs": {func(p *pstate.PresentationState) {
			p.PlanarMPR.Inputs = append(p.PlanarMPR.Inputs, p.PlanarMPR.Inputs[0])
		}, "2 inputs"},
		"askew":         {func(p *pstate.PresentationState) { p.PlanarMPR.HeightDirection = [3]float64{0.6, 0.8, 0} }, "perpendicular"},
		"no series":     {func(p *pstate.PresentationState) { p.PlanarMPR.Inputs[0].SeriesUID = "" }, "C.12.2"},
		"a shape":       {func(p *pstate.PresentationState) { p.PlanarMPR.PresentationLUTShape = "LOG" }, "Presentation LUT Shape"},
		"not an MPR":    {func(p *pstate.PresentationState) { p.Kind = pstate.Grayscale }, "not a Planar MPR"},
		"no view":       {func(p *pstate.PresentationState) { p.PlanarMPR.Width = 0 }, "C.11.26"},
		"no frame of r": {func(p *pstate.PresentationState) { p.PlanarMPR.FrameOfReferenceUID = "" }, "Frame of Reference"},
	} {
		p := mprState(t, vol, [3]float64{1, 1, 2}, [3]float64{1, 0, 0}, [3]float64{0, 1, 0}, 4, 4)
		c.mutate(p)
		src := source(vol)
		if _, err := pstate.RenderMPR(p, src, pstate.RenderOptions{}); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
		if src.instances != 0 {
			t.Errorf("%s: %d instances were read", name, src.instances)
		}
	}

	// A view of more pixels than MaxVoxels, and a volume of more voxels
	// than it, are refused before a pixel is read.
	p := mprState(t, vol, [3]float64{1, 1, 2}, [3]float64{1, 0, 0}, [3]float64{0, 1, 0}, 4, 4)
	src := source(vol)
	for _, limit := range []int64{10, 100} {
		if _, err := pstate.RenderMPR(p, src, pstate.RenderOptions{MaxVoxels: limit}); err == nil || !strings.Contains(err.Error(), "more than") {
			t.Errorf("MaxVoxels %d: %v", limit, err)
		}
	}
	if src.instances != 0 {
		t.Errorf("%d instances were read past the limit", src.instances)
	}

	// Render refuses both kinds, naming RenderMPR.
	for _, k := range []pstate.Kind{pstate.GrayscalePlanarMPR, pstate.CompositingPlanarMPR} {
		q := *p
		q.Kind = k
		if _, err := pstate.Render(&q, vol[0], 1, pstate.RenderOptions{}); err == nil || !strings.Contains(err.Error(), "RenderMPR") {
			t.Errorf("Render of a %s: %v", k, err)
		}
	}
}
