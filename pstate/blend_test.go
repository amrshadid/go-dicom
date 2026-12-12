package pstate_test

import (
	"errors"
	"image"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

// The oracles of these tests are the standard's arithmetic worked by hand
// (PS3.4 N.2.4.3, N.2.6) and the geometry of a linear ramp: a series whose
// stored value is a linear function of the patient position has, at any
// point between its voxel centers, the value of that function there, which
// trilinear interpolation gives exactly. DCMTK does not draw blending.

// series is a stack of images whose stored value at each pixel is value of
// the pixel's patient position, in the Frame of Reference given.
func series(t *testing.T, spec testseries.Spec, frameOfRef string, value func(p [3]float64) float64) []*dataset.Dataset {
	t.Helper()
	imgs := testseries.Build(t, spec)
	o := spec.Orientation
	if o == [6]float64{} {
		o = [6]float64{1, 0, 0, 0, 1, 0}
	}
	for _, ds := range imgs {
		testseries.Set(t, ds, tag.New(0x0020, 0x0052), dataelem.UI, frameOfRef)
		origin := ds.Floats(tag.New(0x0020, 0x0032))
		px := make([]byte, 2*spec.Rows*spec.Columns)
		for r := 0; r < spec.Rows; r++ {
			for c := 0; c < spec.Columns; c++ {
				var p [3]float64
				for k := range p {
					p[k] = origin[k] + float64(c)*spec.PixelSpacing*o[k] + float64(r)*spec.PixelSpacing*o[3+k]
				}
				v := value(p)
				if v < 0 || v > 255 || v != math.Trunc(v) {
					t.Fatalf("a stored value of %g at %v: the fixture wants whole numbers of 0 to 255", v, p)
				}
				i := 2 * (r*spec.Columns + c)
				px[i], px[i+1] = byte(int(v)), byte(int(v)>>8)
			}
		}
		testseries.Set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, px)
	}
	return imgs
}

// values is a fixture of one image whose stored values are given, row by
// row.
func values(t *testing.T, base string, frameOfRef string, rows, columns int, v ...float64) []*dataset.Dataset {
	t.Helper()
	spec := testseries.Spec{UIDBase: base, Rows: rows, Columns: columns, Slices: 1, PixelSpacing: 1, Gap: 2}
	return series(t, spec, frameOfRef, func(p [3]float64) float64 { return v[int(p[1])*columns+int(p[0])] })
}

// identityVOI makes the VOI output the stored value: 0 to 255 is 0 to 1.
var identityVOI = []pstate.VOI{{Window: &pstate.Window{Center: 127.5, Width: 255, Function: "LINEAR_EXACT"}}}

// palette is R = i, G = 255 - i, B = 0, 256 entries of 8 bits.
func palette() *pstate.Palette {
	p := &pstate.Palette{}
	for _, l := range []*pstate.LUT{&p.Red, &p.Green, &p.Blue} {
		l.Bits, l.Data = 8, make([]uint16, 256)
	}
	for i := 0; i < 256; i++ {
		p.Red.Data[i], p.Green.Data[i] = uint16(i), uint16(255-i)
	}
	return p
}

func refs(t *testing.T, imgs []*dataset.Dataset) []derive.InstanceRef {
	t.Helper()
	r, err := derive.RefsOf(imgs)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// blendState is a Blending state of the two series, the superimposed one
// colored by palette().
func blendState(t *testing.T, under, over []*dataset.Dataset, opacity float64, registrations ...derive.InstanceRef) *pstate.PresentationState {
	t.Helper()
	u, o := refs(t, under), refs(t, over)
	return &pstate.PresentationState{
		Kind: pstate.Blending,
		Blending: &pstate.BlendingDetails{
			Inputs: []pstate.BlendInput{
				{Position: "UNDERLYING", StudyUID: u[0].StudyUID, References: u, VOIs: identityVOI},
				{Position: "SUPERIMPOSED", StudyUID: o[0].StudyUID, References: o, VOIs: identityVOI},
			},
			RelativeOpacity: opacity, Registrations: registrations,
		},
		Palette: palette(),
	}
}

// counting is a BlendSource that counts the instances it is asked for.
type counting struct {
	pstate.BlendSource
	instances int
}

func (c *counting) Instance(study, series, uid string) (*dataset.Dataset, error) {
	c.instances++
	return c.BlendSource.Instance(study, series, uid)
}

func source(sets ...[]*dataset.Dataset) *counting {
	var all []*dataset.Dataset
	for _, s := range sets {
		all = append(all, s...)
	}
	return &counting{BlendSource: pstate.MemorySource(all)}
}

func renderBlend(t *testing.T, ps *pstate.PresentationState, img *dataset.Dataset, src pstate.BlendSource) *image.RGBA {
	t.Helper()
	pic, err := pstate.RenderBlend(ps, img, 1, src, pstate.RenderOptions{WholeImage: true})
	if err != nil {
		t.Fatal(err)
	}
	return pic
}

func expectPixels(t *testing.T, name string, pic *image.RGBA, want [][3]uint8) {
	t.Helper()
	w := pic.Bounds().Dx()
	if n := w * pic.Bounds().Dy(); n != len(want) {
		t.Fatalf("%s: %d pixels, want %d", name, n, len(want))
	}
	for i, c := range want {
		got := pic.RGBAAt(i%w, i/w)
		if [3]uint8{got.R, got.G, got.B} != c {
			t.Errorf("%s: pixel (%d, %d) is %v, want %v", name, i%w, i/w, [3]uint8{got.R, got.G, got.B}, c)
		}
	}
}

// TestBlendArithmeticByHand: N.2.4.3 on four pixels worked by hand.
// Relative Opacity 0.25 weighs the superimposed palette color by 0.25 and
// the underlying gray by 0.75; the weights swapped would give pixel (0, 0)
// a red of 191, not 64.
//
//	u = 0,   s = 255: R = .25*255 + 0      = 63.75  -> 64,  G = 0,                 B = 0
//	u = 100, s = 52:  R = 13 + 75          = 88,            G = 50.75 + 75 -> 126, B = 75
//	u = 200, s = 0:   R = 0 + 150          = 150,           G = 63.75 + 150 -> 214, B = 150
//	u = 255, s = 128: R = 32 + 191.25      -> 223,          G = 31.75 + 191.25 = 223, B = 191.25 -> 191
func TestBlendArithmeticByHand(t *testing.T) {
	under := values(t, "1.2.3.10", "1.2.3.99", 2, 2, 0, 100, 200, 255)
	over := values(t, "1.2.3.20", "1.2.3.99", 2, 2, 255, 52, 0, 128)
	src := source(under, over)
	pic := renderBlend(t, blendState(t, under, over, 0.25), under[0], src)
	expectPixels(t, "blend", pic, [][3]uint8{{64, 0, 0}, {88, 126, 75}, {150, 214, 150}, {223, 223, 191}})
	if src.instances != 1 {
		t.Errorf("the source was asked for %d instances; the superimposed image is the one it needs", src.instances)
	}

	// Opacity 1 is the palette color alone, 0 the underlying gray alone.
	expectPixels(t, "opacity 1", renderBlend(t, blendState(t, under, over, 1), under[0], src),
		[][3]uint8{{255, 0, 0}, {52, 203, 0}, {0, 255, 0}, {128, 127, 0}})
	expectPixels(t, "opacity 0", renderBlend(t, blendState(t, under, over, 0), under[0], src),
		[][3]uint8{{0, 0, 0}, {100, 100, 100}, {200, 200, 200}, {255, 255, 255}})
}

// TestBlendPadding: where the superimposed series is not, the underlying
// image is shown alone: our reading of C.11.14, as N.2.6 says for padding.
func TestBlendPadding(t *testing.T) {
	under := values(t, "1.2.3.10", "1.2.3.99", 2, 2, 0, 100, 200, 255)
	gray := [][3]uint8{{0, 0, 0}, {100, 100, 100}, {200, 200, 200}, {255, 255, 255}}

	// One image 2 mm thick, its center 5 mm from the plane: none of it.
	far := testseries.Spec{UIDBase: "1.2.3.30", Rows: 2, Columns: 2, Slices: 1, PixelSpacing: 1, Gap: 2, Origin: [3]float64{0, 0, 5}}
	over := series(t, far, "1.2.3.99", func([3]float64) float64 { return 255 })
	src := source(under, over)
	expectPixels(t, "away", renderBlend(t, blendState(t, under, over, 0.25), under[0], src), gray)
	if src.instances != 0 {
		t.Errorf("a series the plane does not pass through was read: %d instances", src.instances)
	}

	// Within half its thickness of the plane it is there.
	near := far
	near.UIDBase, near.Origin = "1.2.3.31", [3]float64{0, 0, 0.9}
	over = series(t, near, "1.2.3.99", func([3]float64) float64 { return 255 })
	expectPixels(t, "within the slab", renderBlend(t, blendState(t, under, over, 1), under[0], source(under, over)),
		[][3]uint8{{255, 0, 0}, {255, 0, 0}, {255, 0, 0}, {255, 0, 0}})

	// One column wide: the second column of the plane is outside it.
	over = values(t, "1.2.3.32", "1.2.3.99", 2, 1, 255, 255)
	expectPixels(t, "one column", renderBlend(t, blendState(t, under, over, 1), under[0], source(under, over)),
		[][3]uint8{{255, 0, 0}, {100, 100, 100}, {255, 0, 0}, {255, 255, 255}})
}

// ramp is the superimposed value at a patient position: whole at every
// point of the fixtures below, whose coordinates are on half, quarter and
// eighth millimeters.
func ramp(p [3]float64) float64 { return 2*p[0] + 4*p[1] + 8*p[2] + 10 }

// expectRamp checks a blend of opacity 0.2 over an underlying gray of 100
// against the ramp at the patient position of each pixel, through the
// state's registration when it has one (to, the position in the
// superimposed series' Frame of Reference); a position outside the
// superimposed volume shows the gray. 0.2*s + 80 is never a half, so the
// rounding is never a tie.
func expectRamp(t *testing.T, name string, pic *image.RGBA, under testseries.Spec, inside func(q [3]float64) bool, to func(p [3]float64) [3]float64) {
	t.Helper()
	o := under.Orientation
	if o == [6]float64{} {
		o = [6]float64{1, 0, 0, 0, 1, 0}
	}
	var want [][3]uint8
	for r := 0; r < under.Rows; r++ {
		for c := 0; c < under.Columns; c++ {
			var p [3]float64
			for k := range p {
				p[k] = under.Origin[k] + float64(c)*under.PixelSpacing*o[k] + float64(r)*under.PixelSpacing*o[3+k]
			}
			q := to(p)
			if !inside(q) {
				want = append(want, [3]uint8{100, 100, 100})
				continue
			}
			s := ramp(q)
			want = append(want, [3]uint8{uint8(math.Round(0.2*s + 80)), uint8(math.Round(0.2*(255-s) + 80)), 80})
		}
	}
	expectPixels(t, name, pic, want)
}

// TestBlendGeometryAgainstTheRamp: the superimposed series, 8 by 8 by 6
// voxels a millimeter apart from the origin, is read between its voxels
// on planes shifted, turned and finer than its own.
func TestBlendGeometryAgainstTheRamp(t *testing.T) {
	volumeSpec := testseries.Spec{UIDBase: "1.2.3.40", Rows: 8, Columns: 8, Slices: 6, PixelSpacing: 1, Gap: 1}
	over := series(t, volumeSpec, "1.2.3.99", ramp)
	inVolume := func(q [3]float64) bool {
		return q[0] >= 0 && q[0] <= 7 && q[1] >= 0 && q[1] <= 7 && q[2] >= 0 && q[2] <= 5
	}
	same := func(p [3]float64) [3]float64 { return p }
	for name, spec := range map[string]testseries.Spec{
		"between voxels": {Rows: 4, Columns: 4, PixelSpacing: 1, Origin: [3]float64{1.5, 2.5, 2.25}},
		"turned a quarter, half a millimeter": {Rows: 4, Columns: 4, PixelSpacing: 0.5,
			Orientation: testseries.RotatedAboutZ(math.Pi / 2), Origin: [3]float64{5.5, 1.5, 3.125}},
		"partly outside": {Rows: 4, Columns: 4, PixelSpacing: 1, Origin: [3]float64{5.5, 0.5, 1.5}},
	} {
		spec.UIDBase, spec.Slices, spec.Gap = "1.2.3.50", 1, 1
		under := series(t, spec, "1.2.3.99", func([3]float64) float64 { return 100 })
		pic := renderBlend(t, blendState(t, under, over, 0.2), under[0], source(under, over))
		expectRamp(t, name, pic, spec, inVolume, same)
	}
}

// spatialRegistration is a Spatial Registration into Frame of Reference
// target that registers from by the matrix given, row by row.
func spatialRegistration(t *testing.T, uid, target, from string, matrix [16]float64) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	testseries.Set(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.66.1")
	testseries.Set(t, ds, tag.New(0x0008, 0x0018), dataelem.UI, uid)
	testseries.Set(t, ds, tag.New(0x0020, 0x0052), dataelem.UI, target)
	item := func(frameOfRef string, m [16]float64) *dataset.Dataset {
		mat := dataset.NewDataset()
		testseries.Set(t, mat, tag.New(0x3006, 0x00C6), dataelem.DS, m[:])
		testseries.Set(t, mat, tag.New(0x0070, 0x030C), dataelem.CS, "RIGID")
		reg := dataset.NewDataset()
		if err := reg.SetSequence(tag.New(0x0070, 0x030A), mat); err != nil {
			t.Fatal(err)
		}
		it := dataset.NewDataset()
		testseries.Set(t, it, tag.New(0x0020, 0x0052), dataelem.UI, frameOfRef)
		if err := it.SetSequence(tag.New(0x0070, 0x0309), reg); err != nil {
			t.Fatal(err)
		}
		return it
	}
	identity := [16]float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	if err := ds.SetSequence(tag.New(0x0070, 0x0308), item(target, identity), item(from, matrix)); err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestBlendRegistration: the superimposed series is in Frame of Reference
// B; a Spatial Registration takes B to A, the underlying image's, by a
// quarter turn about z and a shift: a = R b + t, R (x, y, z) = (-y, x, z),
// t = (10, -3, 0.5). The pixel at a shows the ramp at b = R^T (a - t) =
// (a_y + 3, 10 - a_x, a_z - 0.5). The matrix applied the other way, b = R a
// + t, gives other values, and most of the plane outside the volume.
func TestBlendRegistration(t *testing.T) {
	over := series(t, testseries.Spec{UIDBase: "1.2.3.40", Rows: 8, Columns: 8, Slices: 6, PixelSpacing: 1, Gap: 1}, "1.2.3.98", ramp)
	spec := testseries.Spec{UIDBase: "1.2.3.50", Rows: 4, Columns: 4, Slices: 1, PixelSpacing: 1, Gap: 1, Origin: [3]float64{4.5, -1.5, 3.25}}
	under := series(t, spec, "1.2.3.99", func([3]float64) float64 { return 100 })
	reg := spatialRegistration(t, "1.2.3.60", "1.2.3.99", "1.2.3.98", [16]float64{0, -1, 0, 10, 1, 0, 0, -3, 0, 0, 1, 0.5, 0, 0, 0, 1})
	ref := derive.InstanceRef{SOPClassUID: "1.2.840.10008.5.1.4.1.1.66.1", SOPInstanceUID: "1.2.3.60"}
	pic := renderBlend(t, blendState(t, under, over, 0.2, ref), under[0], source(under, over, []*dataset.Dataset{reg}))
	expectRamp(t, "registered", pic, spec,
		func(q [3]float64) bool {
			return q[0] >= 0 && q[0] <= 7 && q[1] >= 0 && q[1] <= 7 && q[2] >= 0 && q[2] <= 5
		},
		func(a [3]float64) [3]float64 { return [3]float64{a[1] + 3, 10 - a[0], a[2] - 0.5} })

	// With no registration two Frames of Reference are not placed together.
	_, err := pstate.RenderBlend(blendState(t, under, over, 0.2), under[0], 1, source(under, over), pstate.RenderOptions{WholeImage: true})
	if err == nil || !strings.Contains(err.Error(), "no Spatial Registration") {
		t.Errorf("two Frames of Reference and no registration: %v", err)
	}
	// A deformable one is not applied.
	deformable := derive.InstanceRef{SOPClassUID: "1.2.840.10008.5.1.4.1.1.66.3", SOPInstanceUID: "1.2.3.61"}
	_, err = pstate.RenderBlend(blendState(t, under, over, 0.2, deformable), under[0], 1, source(under, over), pstate.RenderOptions{})
	if err == nil || !strings.Contains(err.Error(), "Deformable") {
		t.Errorf("a deformable registration: %v", err)
	}
}

// TestBlendHostileSeriesRefusedUnread: a superimposed image whose header
// says 65535 by 65535 pixels and two billion frames is refused on its
// header: no instance is read and next to nothing is allocated, and so is
// one of two frames that size. A limit
// of a caller's own holds too.
func TestBlendHostileSeriesRefusedUnread(t *testing.T) {
	under := values(t, "1.2.3.10", "1.2.3.99", 2, 2, 0, 100, 200, 255)
	over := values(t, "1.2.3.20", "1.2.3.99", 2, 2, 255, 52, 0, 128)
	hostile := over[0].Clone()
	testseries.Set(t, hostile, tag.New(0x0028, 0x0010), dataelem.US, uint16(65535))
	testseries.Set(t, hostile, tag.New(0x0028, 0x0011), dataelem.US, uint16(65535))
	testseries.Set(t, hostile, tag.New(0x0028, 0x0008), dataelem.IS, "2147483647")
	hostile.Remove(tag.New(0x7FE0, 0x0010))
	src := source(under, []*dataset.Dataset{hostile})
	state := blendState(t, under, over, 0.25)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := pstate.RenderBlend(state, under[0], 1, src, pstate.RenderOptions{WholeImage: true})
	runtime.ReadMemStats(&after)
	// Two billion frames with no functional groups are refused by volume:
	// nothing places them.
	if err == nil {
		t.Fatal("a hostile header was drawn")
	}
	if src.instances != 0 {
		t.Errorf("the hostile series was read: %d instances", src.instances)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 32<<20 {
		t.Errorf("refusing it allocated %d bytes", grew)
	}

	// Two frames placed by a Grid Frame Offset Vector, of 65535 by 65535
	// pixels each, are refused on their voxels, also unread.
	testseries.Set(t, hostile, tag.New(0x0028, 0x0008), dataelem.IS, "2")
	testseries.Set(t, hostile, tag.New(0x3004, 0x000C), dataelem.DS, `0\1`)
	src = source(under, []*dataset.Dataset{hostile})
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err = pstate.RenderBlend(state, under[0], 1, src, pstate.RenderOptions{WholeImage: true})
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "voxels") {
		t.Fatalf("65535 by 65535 by 2: %v", err)
	}
	if src.instances != 0 {
		t.Errorf("the hostile series was read: %d instances", src.instances)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 32<<20 {
		t.Errorf("refusing it allocated %d bytes", grew)
	}

	_, err = pstate.RenderBlend(state, under[0], 1, source(under, over), pstate.RenderOptions{MaxVoxels: 3})
	if err == nil || !strings.Contains(err.Error(), "more than 3") {
		t.Errorf("MaxVoxels 3: %v", err)
	}
}

// TestBlendRefusals: what RenderBlend does not draw is refused by name.
func TestBlendRefusals(t *testing.T) {
	under := values(t, "1.2.3.10", "1.2.3.99", 2, 2, 0, 100, 200, 255)
	over := values(t, "1.2.3.20", "1.2.3.99", 2, 2, 255, 52, 0, 128)
	src := source(under, over)
	for name, c := range map[string]struct {
		mutate func(p *pstate.PresentationState)
		img    *dataset.Dataset
		says   string
	}{
		"not a blend":         {func(p *pstate.PresentationState) { p.Kind = pstate.Grayscale }, under[0], "Render draws it"},
		"the superimposed":    {func(*pstate.PresentationState) {}, over[0], "not one of the images"},
		"two underlying":      {func(p *pstate.PresentationState) { p.Blending.Inputs[1].Position = "UNDERLYING" }, under[0], "two UNDERLYING"},
		"opacity 2":           {func(p *pstate.PresentationState) { p.Blending.RelativeOpacity = 2 }, under[0], "Relative Opacity"},
		"a position of none":  {func(p *pstate.PresentationState) { p.Blending.Inputs[1].Position = "OVER" }, under[0], "Blending Position"},
		"no superimposed ref": {func(p *pstate.PresentationState) { p.Blending.Inputs[1].References = nil }, under[0], "names no images"},
	} {
		p := blendState(t, under, over, 0.5)
		c.mutate(p)
		_, err := pstate.RenderBlend(p, c.img, 1, src, pstate.RenderOptions{})
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A series the source does not hold is its error, wrapped.
	missing := errors.New("not held here")
	_, err := pstate.RenderBlend(blendState(t, under, over, 0.5), under[0], 1, failing{missing}, pstate.RenderOptions{})
	if !errors.Is(err, missing) {
		t.Errorf("a missing series: %v", err)
	}

	// Render refuses both kinds, naming RenderBlend.
	for _, k := range []pstate.Kind{pstate.Blending, pstate.AdvancedBlending} {
		p := blendState(t, under, over, 0.5)
		p.Kind = k
		if _, err := pstate.Render(p, under[0], 1, pstate.RenderOptions{}); err == nil || !strings.Contains(err.Error(), "RenderBlend") {
			t.Errorf("Render of a %s: %v", k, err)
		}
	}
}

type failing struct{ err error }

func (f failing) Series(string, string) ([]*dataset.Dataset, error) { return nil, f.err }
func (f failing) Instance(string, string, string) (*dataset.Dataset, error) {
	return nil, f.err
}

// advanced is an Advanced Blending state of the series, input n the n-th.
func advanced(t *testing.T, steps []pstate.BlendStep, inputs ...[]*dataset.Dataset) *pstate.PresentationState {
	t.Helper()
	d := &pstate.AdvancedBlendingDetails{Steps: steps, FrameOfReferenceUID: "1.2.3.99"}
	for i, s := range inputs {
		r := refs(t, s)
		d.Inputs = append(d.Inputs, pstate.AdvancedInput{Number: i + 1, StudyUID: r[0].StudyUID, SeriesUID: r[0].SeriesUID, VOIs: identityVOI})
	}
	return &pstate.PresentationState{Kind: pstate.AdvancedBlending, AdvancedBlending: d}
}

// TestAdvancedBlendingByHand: input 1 gray, input 2 through the palette,
// input 3 gray with a threshold that shows 100 and up; FOREGROUND of 2 over
// 1 at 0.25 makes input 4, and EQUAL of 4 and 3 is shown. Worked by hand:
//
//	pixel  u    s    t    step 1 (FOREGROUND)        step 2 (EQUAL)
//	0      0    255  40   (63.75, 0, 0)              t is padding: (64, 0, 0)
//	1      102  52   120  (89.5, 127.25, 76.5)       halves: (104.75, 123.625, 98.25) -> (105, 124, 98)
//	2      200  0    99   (150, 213.75, 150)         t is padding: (150, 214, 150)
//	3      255  128  255  (223.25, 223, 191.25)      halves: (239.125, 239, 223.125) -> (239, 239, 223)
func TestAdvancedBlendingByHand(t *testing.T) {
	one := values(t, "1.2.3.10", "1.2.3.99", 2, 2, 0, 102, 200, 255)
	two := values(t, "1.2.3.20", "1.2.3.99", 2, 2, 255, 52, 0, 128)
	three := values(t, "1.2.3.30", "1.2.3.99", 2, 2, 40, 120, 99, 255)
	steps := []pstate.BlendStep{
		{Mode: "FOREGROUND", Inputs: []int{2, 1}, RelativeOpacity: 0.25, Output: 4},
		{Mode: "EQUAL", Inputs: []int{4, 3}},
	}
	p := advanced(t, steps, one, two, three)
	p.AdvancedBlending.Inputs[1].Palette = palette()
	p.AdvancedBlending.Inputs[2].Thresholds = []pstate.Threshold{{Type: "GREATER_OR_EQUAL", Values: []float64{100}}}
	src := source(one, two, three)
	expectPixels(t, "advanced", renderBlend(t, p, one[0], src),
		[][3]uint8{{64, 0, 0}, {105, 124, 98}, {150, 214, 150}, {239, 239, 223}})

	// Geometry for Display puts the blend on input 3's grid, which is
	// the same here: the picture is too.
	p.AdvancedBlending.Inputs[2].GeometryForDisplay = true
	expectPixels(t, "drawn on input 3", renderBlend(t, p, three[0], src),
		[][3]uint8{{64, 0, 0}, {105, 124, 98}, {150, 214, 150}, {239, 239, 223}})
	if _, err := pstate.RenderBlend(p, one[0], 1, src, pstate.RenderOptions{}); err == nil {
		t.Error("input 1's image when input 3 is the geometry for display was drawn")
	}

	// A pixel padding in every input is black; one input EQUAL is itself.
	none := advanced(t, []pstate.BlendStep{{Mode: "EQUAL", Inputs: []int{1}}}, three)
	none.AdvancedBlending.Inputs[0].Thresholds = []pstate.Threshold{{Type: "RANGE_INCL", Values: []float64{100, 200}}}
	expectPixels(t, "thresholded alone", renderBlend(t, none, three[0], src),
		[][3]uint8{{0, 0, 0}, {120, 120, 120}, {0, 0, 0}, {0, 0, 0}})

	for name, c := range map[string]struct {
		mutate func(p *pstate.PresentationState)
		says   string
	}{
		"time series":        {func(p *pstate.PresentationState) { p.AdvancedBlending.Inputs[0].TimeSeries = true }, "Time Series"},
		"a step of no input": {func(p *pstate.PresentationState) { p.AdvancedBlending.Steps[1].Inputs = []int{9} }, "names input 9"},
		"three foreground":   {func(p *pstate.PresentationState) { p.AdvancedBlending.Steps[0].Inputs = []int{1, 2, 3} }, "two inputs"},
		"no step shown":      {func(p *pstate.PresentationState) { p.AdvancedBlending.Steps[1].Output = 5 }, "no blending step"},
		"a mode of none":     {func(p *pstate.PresentationState) { p.AdvancedBlending.Steps[1].Mode = "MAX" }, "Blending Mode"},
		"a threshold type": {func(p *pstate.PresentationState) {
			p.AdvancedBlending.Inputs[2].Thresholds = []pstate.Threshold{{Type: "ABOUT", Values: []float64{1}}}
		}, "Threshold Type"},
		"a range of one": {func(p *pstate.PresentationState) {
			p.AdvancedBlending.Inputs[2].Thresholds = []pstate.Threshold{{Type: "RANGE_EXCL", Values: []float64{1}}}
		}, "1 values"},
	} {
		q := advanced(t, append([]pstate.BlendStep(nil), steps...), one, two, three)
		c.mutate(q)
		if _, err := pstate.RenderBlend(q, one[0], 1, src, pstate.RenderOptions{}); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestThresholdTypes: each type of C.11.33.1.2 at its bounds.
func TestThresholdTypes(t *testing.T) {
	img := values(t, "1.2.3.10", "1.2.3.99", 1, 5, 9, 10, 15, 20, 21)
	for typ, want := range map[string]string{
		"RANGE_INCL":       ".XXX.",
		"RANGE_EXCL":       "..X..",
		"GREATER_OR_EQUAL": "..XXX",
		"LESS_OR_EQUAL":    "XXX..",
		"GREATER_THAN":     "...XX",
		"LESS_THAN":        "XX...",
	} {
		v := []float64{15}
		if strings.HasPrefix(typ, "RANGE") {
			v = []float64{10, 20}
		}
		p := advanced(t, []pstate.BlendStep{{Mode: "EQUAL", Inputs: []int{1}}}, img)
		p.AdvancedBlending.Inputs[0].Thresholds = []pstate.Threshold{{Type: typ, Values: v}}
		pic := renderBlend(t, p, img[0], source(img))
		var got string
		for x := 0; x < 5; x++ {
			// A pixel shown is its value, 9 to 21; padding is black.
			if pic.RGBAAt(x, 0).R == 0 {
				got += "."
			} else {
				got += "X"
			}
		}
		if got != want {
			t.Errorf("%s: shown %s, want %s", typ, got, want)
		}
	}
}
