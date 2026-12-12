package pstate

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/pixelsize"
	"github.com/amrshadid/go-dicom/internal/render"
	"github.com/amrshadid/go-dicom/registration"
	"github.com/amrshadid/go-dicom/volume"
)

// BlendSource gives RenderBlend the instances a blending state names
// besides the image shown. An error it returns is returned by RenderBlend
// wrapped, so that a caller can tell a series it does not hold from a
// state that cannot be drawn.
type BlendSource interface {
	// Series returns the instances of a series. RenderBlend reads only
	// their attributes, the geometry of each image or frame, so Pixel Data
	// need not be in them; it asks Instance for each instance whose pixels
	// it needs.
	Series(studyUID, seriesUID string) ([]*dataset.Dataset, error)
	// Instance returns one instance whole, Pixel Data included: an image of
	// a series Series gave, or a Spatial Registration the state references,
	// which the state names by its SOP Instance UID alone, so that
	// studyUID and seriesUID are "" for it.
	Instance(studyUID, seriesUID, sopInstanceUID string) (*dataset.Dataset, error)
}

// MemorySource is a BlendSource of data sets in memory: the images of every
// series a state names, and the Spatial Registrations it references.
func MemorySource(datasets []*dataset.Dataset) BlendSource {
	return memorySource(datasets)
}

type memorySource []*dataset.Dataset

func (m memorySource) Series(study, series string) ([]*dataset.Dataset, error) {
	var out []*dataset.Dataset
	for _, ds := range m {
		if ds != nil && ds.TextOrEmpty(tagSeriesUID) == series && (study == "" || ds.TextOrEmpty(tagStudyUID) == study) {
			out = append(out, ds)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("pstate: no instance of series %s", series)
	}
	return out, nil
}

func (m memorySource) Instance(_, _, uid string) (*dataset.Dataset, error) {
	for _, ds := range m {
		if ds != nil && ds.TextOrEmpty(tagSOPInstance) == uid {
			return ds, nil
		}
	}
	return nil, fmt.Errorf("pstate: no instance %s", uid)
}

// RenderBlend draws a Blending Softcopy Presentation State (PS3.3 C.11.14)
// or an Advanced Blending Presentation State (C.11.33, C.11.34) on one
// frame, counted from 1, of an image: the frame is the grid the blend is
// drawn on, and src gives the other series.
//
// The grid is our reading where the standard leaves it open. C.11.14 does
// not say which input's grid the blend is drawn on; RenderBlend draws it on
// the UNDERLYING frame asked for, which must be one of the underlying
// images. An Advanced Blending state draws it on the input whose Geometry
// for Display is TRUE, as C.11.33 says, and when none is, on input 1, a
// choice C.11.33 leaves to the application.
//
// Every other input is put on that grid. Its Frame of Reference is related
// to the grid's by the Spatial Registration the state references for it, or
// is the same one; a pair of neither is refused, as is a Deformable Spatial
// Registration. A referenced registration is applied even when the Frames of
// Reference are the same (C.11.33). Only the slices of the series the frame
// passes through are read, at most RenderOptions.MaxVoxels voxels, and they
// are resampled trilinearly ([volume.Resample]) at the centers of the
// frame's pixels. A series of one image is taken as a slab its Slice
// Thickness thick.
//
// Each input goes through its Modality LUT and VOI LUT (PS3.4 N.2.4.1), the
// state's where it gives them and the image's own where it does not, and
// no Presentation LUT. Its VOI output range is mapped to 0 to 1; an input
// with no VOI LUT, given none, spans the range its stored values can hold.
// A grayscale input with a palette (the state's for the SUPERIMPOSED input
// of a Blending state, an input's own for an Advanced Blending one) is
// looked up in it, the VOI output range scaled to the table's entries and
// the entries to 0 to 1 by their bits (N.2.4.2); one with none is R = G = B.
// The VOI output is taken at 8 bits, as [dataset.Dataset.RenderFrame] draws
// it, before it is resampled and looked up: 256 levels, so a palette of more
// entries than that, 4096 say, is indexed in 256 steps. The picture made is
// 8-bit too.
//
// The inputs are then blended (N.2.4.3, N.2.6): FOREGROUND weighs the first
// input by the Relative Opacity and the second by one minus it; EQUAL weighs
// each by one over the number of inputs that are not padding there. A pixel
// of an input outside its series, or that its Threshold Sequence does not
// show, is padding: it is our reading for a Blending state, of which
// C.11.14 says nothing, that the underlying image is then shown alone, as
// N.2.6 says for padding. A pixel that is padding in every input is black.
// A Blending state's ICC profile is applied (RenderOptions.ColorSpace).
//
// The result then goes through the displayed area, the rotation and flip and
// the annotations as Render's does. Time Series Blending is refused.
func RenderBlend(ps *PresentationState, img *dataset.Dataset, frame int, src BlendSource, opts RenderOptions) (*image.RGBA, error) {
	if ps == nil || img == nil || src == nil {
		return nil, errors.New("pstate: no presentation state, image or source")
	}
	warn := opts.Warn
	if warn == nil {
		warn = func(string) {}
	}
	plan, err := ps.blendPlan()
	if err != nil {
		return nil, err
	}
	instance := img.TextOrEmpty(tagSOPInstance)
	shown := plan.inputs[plan.display]
	if !shown.holds(img, frame) {
		return nil, fmt.Errorf("pstate: frame %d of %s is not one of the images the blend is drawn on (%s)", frame, instance, shown.name)
	}
	if err := ps.rotationError(); err != nil {
		return nil, err
	}
	b := &blender{plan: plan, img: img, frame: frame, src: src, warn: warn,
		limit: opts.MaxVoxels, registrations: map[string]*loadedRegistration{}}
	if b.limit <= 0 {
		b.limit = maxRenderPixels
	}
	// Three values a voxel are counted in an int, which is 32 bits on a
	// 32-bit build.
	b.limit = min(b.limit, int64(math.MaxInt/4))
	if err := b.grid(); err != nil {
		return nil, err
	}
	layers := map[int]*layer{}
	for i := range plan.inputs {
		l, err := b.layer(&plan.inputs[i])
		if err != nil {
			return nil, err
		}
		layers[plan.inputs[i].number] = l
	}
	var shownLayer *layer
	for i, step := range plan.steps {
		var in []*layer
		for _, n := range step.Inputs {
			l, ok := layers[n]
			if !ok {
				return nil, fmt.Errorf("pstate: blending step %d names input %d, which no input or earlier step gives (PS3.3 C.11.34)", i+1, n)
			}
			in = append(in, l)
		}
		out, err := blend(step.Mode, step.RelativeOpacity, in)
		if err != nil {
			return nil, fmt.Errorf("pstate: blending step %d: %w", i+1, err)
		}
		if step.Output != 0 {
			layers[step.Output] = out
		} else {
			shownLayer = out
		}
	}
	if shownLayer == nil {
		return nil, errors.New("pstate: no blending step is the one shown: every Blending Display Sequence item names an output (PS3.3 C.11.34)")
	}
	pic := shownLayer.picture(b.rows, b.columns)
	if err := ps.manage(&samples{rect: pic.Bounds(), color: pic}, opts.ColorSpace); err != nil {
		return nil, err
	}
	return ps.present(pic, img, instance, frame, &opts, warn)
}

// BlendDrawnOn names the images RenderBlend draws a blending state on: the
// UNDERLYING images of a Blending state; the input of an Advanced Blending
// state whose Geometry for Display is TRUE, or else input 1. It gives the
// study and series and the images named in it with their frames, none
// when the input is all of the series.
func (p *PresentationState) BlendDrawnOn() (studyUID, seriesUID string, images []derive.InstanceRef, err error) {
	plan, err := p.blendPlan()
	if err != nil {
		return "", "", nil, err
	}
	in := plan.inputs[plan.display]
	return in.study, in.series, in.refs, nil
}

// blendInput is one input of a blend, of either kind of state.
type blendInput struct {
	number     int
	name       string
	study      string
	series     string
	refs       []derive.InstanceRef
	modality   *ModalityLUT
	vois       []VOI
	palette    *Palette
	thresholds []Threshold
	// registrations are those the input may be registered by.
	registrations []derive.InstanceRef
	// grayscale says the input must be grayscale (PS3.4 N.2.4).
	grayscale bool
}

// holds says whether the frame of the image is one of the input's.
func (in *blendInput) holds(img *dataset.Dataset, frame int) bool {
	if img.TextOrEmpty(tagSeriesUID) != in.series {
		return false
	}
	return applies(in.refs, img.TextOrEmpty(tagSOPInstance), frame)
}

// plan is a state's blend: its inputs, which of them is drawn on, and the
// steps.
type plan struct {
	inputs  []blendInput
	display int
	steps   []BlendStep
	// common is the Frame of Reference the inputs are registered into, ""
	// for the shown image's.
	common string
}

// blendPlan reads the blend of a Blending or an Advanced Blending state
// into one plan: a Blending state is an Advanced Blending state of two
// inputs and a FOREGROUND step, the superimposed input first.
func (p *PresentationState) blendPlan() (*plan, error) {
	switch {
	case p.Kind == Blending && p.Blending != nil:
		return p.Blending.plan(p.Palette)
	case p.Kind == AdvancedBlending && p.AdvancedBlending != nil:
		return p.AdvancedBlending.plan()
	}
	return nil, fmt.Errorf("pstate: a %s is not a blending state; Render draws it", p.Kind)
}

func (b *BlendingDetails) plan(palette *Palette) (*plan, error) {
	out := &plan{display: -1}
	super := -1
	for _, in := range b.Inputs {
		bi := blendInput{name: in.Position, study: in.StudyUID, refs: in.References, modality: in.ModalityLUT,
			vois: in.VOIs, registrations: b.Registrations, grayscale: true}
		for _, r := range in.References {
			if bi.series == "" {
				bi.series = r.SeriesUID
			} else if r.SeriesUID != bi.series {
				return nil, fmt.Errorf("pstate: the %s images of the Blending state are in more than one series", in.Position)
			}
		}
		if bi.series == "" {
			return nil, fmt.Errorf("pstate: the %s item of the Blending Sequence names no images (PS3.3 C.11.14)", in.Position)
		}
		switch in.Position {
		case "UNDERLYING":
			if out.display >= 0 {
				return nil, errors.New("pstate: the Blending Sequence has two UNDERLYING items (PS3.3 C.11.14)")
			}
			bi.number, out.display = 1, len(out.inputs)
		case "SUPERIMPOSED":
			if super >= 0 {
				return nil, errors.New("pstate: the Blending Sequence has two SUPERIMPOSED items (PS3.3 C.11.14)")
			}
			bi.number, bi.palette, super = 2, palette, len(out.inputs)
		default:
			return nil, fmt.Errorf("pstate: a Blending Position of %q; it is UNDERLYING or SUPERIMPOSED (PS3.3 C.11.14)", in.Position)
		}
		out.inputs = append(out.inputs, bi)
	}
	if out.display < 0 || super < 0 {
		return nil, errors.New("pstate: the Blending Sequence does not have one UNDERLYING and one SUPERIMPOSED item (PS3.3 C.11.14)")
	}
	if a := b.RelativeOpacity; !(a >= 0 && a <= 1) {
		return nil, fmt.Errorf("pstate: a Relative Opacity of %g; it is 0 to 1 (PS3.3 C.11.14)", a)
	}
	out.steps = []BlendStep{{Mode: "FOREGROUND", Inputs: []int{2, 1}, RelativeOpacity: b.RelativeOpacity}}
	return out, nil
}

func (a *AdvancedBlendingDetails) plan() (*plan, error) {
	out := &plan{display: -1, steps: a.Steps, common: a.FrameOfReferenceUID}
	numbers := map[int]bool{}
	for i, in := range a.Inputs {
		if in.TimeSeries {
			return nil, fmt.Errorf("pstate: input %d is a Time Series Blending, which is not drawn", in.Number)
		}
		if numbers[in.Number] {
			return nil, fmt.Errorf("pstate: two inputs are Blending Input Number %d (PS3.3 C.11.33)", in.Number)
		}
		numbers[in.Number] = true
		bi := blendInput{number: in.Number, name: fmt.Sprintf("input %d", in.Number), study: in.StudyUID,
			series: in.SeriesUID, refs: in.References, vois: in.VOIs, palette: in.Palette, thresholds: in.Thresholds}
		if in.Registration != nil {
			bi.registrations = []derive.InstanceRef{*in.Registration}
		}
		if in.GeometryForDisplay {
			if out.display >= 0 && a.Inputs[out.display].GeometryForDisplay {
				return nil, errors.New("pstate: two inputs have Geometry for Display TRUE (PS3.3 C.11.33)")
			}
			out.display = i
		} else if in.Number == 1 && out.display < 0 {
			out.display = i
		}
		out.inputs = append(out.inputs, bi)
	}
	if len(out.inputs) == 0 {
		return nil, errors.New("pstate: the Advanced Blending Sequence has no input (PS3.3 C.11.33)")
	}
	if out.display < 0 {
		out.display = 0
	}
	for i, s := range a.Steps {
		if s.Output != 0 && numbers[s.Output] {
			return nil, fmt.Errorf("pstate: blending step %d gives Blending Input Number %d, which an input has (PS3.3 C.11.34)", i+1, s.Output)
		}
		if s.Output != 0 {
			numbers[s.Output] = true
		}
	}
	if len(a.Steps) == 0 {
		return nil, errors.New("pstate: the Blending Display Sequence has no item (PS3.3 C.11.34)")
	}
	return out, nil
}

// layer is an input made RGB on the grid the blend is drawn on: three values
// of 0 to 1 a pixel, and whether the pixel is padding.
type layer struct {
	rgb []float64
	pad []bool
}

// blend is one step of PS3.4 N.2.6. Padding pixels have opacity 0: of two
// FOREGROUND inputs one that is padding gives way to the other, and a pixel
// that is padding in every input is padding.
func blend(mode string, opacity float64, in []*layer) (*layer, error) {
	if len(in) == 0 {
		return nil, errors.New("it names no input")
	}
	n := len(in[0].pad)
	out := &layer{rgb: make([]float64, 3*n), pad: make([]bool, n)}
	switch mode {
	case "FOREGROUND":
		if len(in) != 2 {
			return nil, fmt.Errorf("FOREGROUND blends two inputs, not %d (PS3.3 C.11.34)", len(in))
		}
		if !(opacity >= 0 && opacity <= 1) {
			return nil, fmt.Errorf("a Relative Opacity of %g; it is 0 to 1", opacity)
		}
		first, second := in[0], in[1]
		for i := 0; i < n; i++ {
			switch {
			case first.pad[i] && second.pad[i]:
				out.pad[i] = true
			case first.pad[i]:
				copy(out.rgb[3*i:3*i+3], second.rgb[3*i:3*i+3])
			case second.pad[i]:
				copy(out.rgb[3*i:3*i+3], first.rgb[3*i:3*i+3])
			default:
				for c := 3 * i; c < 3*i+3; c++ {
					out.rgb[c] = opacity*first.rgb[c] + (1-opacity)*second.rgb[c]
				}
			}
		}
	case "EQUAL":
		for i := 0; i < n; i++ {
			count := 0
			for _, l := range in {
				if !l.pad[i] {
					count++
				}
			}
			if count == 0 {
				out.pad[i] = true
				continue
			}
			weight := 1 / float64(count)
			for _, l := range in {
				if l.pad[i] {
					continue
				}
				for c := 3 * i; c < 3*i+3; c++ {
					out.rgb[c] += weight * l.rgb[c]
				}
			}
		}
	default:
		return nil, fmt.Errorf("a Blending Mode of %q; it is FOREGROUND or EQUAL (PS3.3 C.11.34)", mode)
	}
	return out, nil
}

// picture is the layer as 8-bit samples, padding black.
func (l *layer) picture(rows, columns int) *image.RGBA {
	pic := image.NewRGBA(image.Rect(0, 0, columns, rows))
	for i := range l.pad {
		c := color.RGBA{A: 255}
		if !l.pad[i] {
			c.R, c.G, c.B = render.Clamp8(255*l.rgb[3*i]), render.Clamp8(255*l.rgb[3*i+1]), render.Clamp8(255*l.rgb[3*i+2])
		}
		pic.SetRGBA(i%columns, i/columns, c)
	}
	return pic
}

// blender holds what drawing one blend needs.
type blender struct {
	plan  *plan
	img   *dataset.Dataset
	frame int
	src   BlendSource
	warn  func(string)
	limit int64

	rows, columns int
	target        *volume.Volume
	// frameOfRef is the Frame of Reference of the image shown.
	frameOfRef    string
	registrations map[string]*loadedRegistration
}

// loadedRegistration is a Spatial Registration read: the Frame of Reference
// it registers into, and the matrix from each it registers.
type loadedRegistration struct {
	target string
	from   map[string]registration.Matrix
}

// grid reads the grid of the frame shown.
func (b *blender) grid() error {
	plane, err := volume.PlaneOf(b.img, b.frame-1)
	if err != nil {
		return fmt.Errorf("pstate: the frame the blend is drawn on: %w", err)
	}
	if n, ok := pixelsize.Mul(int64(plane.Rows), int64(plane.Columns)); !ok || n > b.limit {
		return fmt.Errorf("pstate: the frame the blend is drawn on is %d by %d pixels, more than %d", plane.Rows, plane.Columns, b.limit)
	}
	b.rows, b.columns = plane.Rows, plane.Columns
	b.target, err = volume.Orthogonal(plane.Position, plane.Orientation, plane.PixelSpacing, 1, 1, plane.Rows, plane.Columns)
	if err != nil {
		return fmt.Errorf("pstate: the frame the blend is drawn on: %w", err)
	}
	b.frameOfRef = b.img.TextOrEmpty(tagFrameOfReference)
	return nil
}

// layer is the input on the grid.
func (b *blender) layer(in *blendInput) (*layer, error) {
	n := b.rows * b.columns
	if b.plan.display >= 0 && in == &b.plan.inputs[b.plan.display] {
		ch, shown, err := b.values(in, b.img, b.frame-1)
		if err != nil {
			return nil, err
		}
		if len(ch[0]) != n {
			return nil, fmt.Errorf("pstate: the frame shown has %d pixels, where its geometry says %d", len(ch[0]), n)
		}
		return in.colored(ch, shown)
	}
	return b.resampled(in)
}

// resampled reads the slices of the input's series the grid passes through
// and resamples them on it.
func (b *blender) resampled(in *blendInput) (*layer, error) {
	headers, err := b.headers(in)
	if err != nil {
		return nil, err
	}
	return b.resampledFrom(in, headers)
}

// headers are the headers of the input's images, as the source gives them.
func (b *blender) headers(in *blendInput) ([]*dataset.Dataset, error) {
	headers, err := b.src.Series(in.study, in.series)
	if err != nil {
		return nil, fmt.Errorf("pstate: the series of %s: %w", in.name, err)
	}
	if len(in.refs) > 0 {
		var named []*dataset.Dataset
		for _, ds := range headers {
			if ds != nil && referenced(in.refs, ds.TextOrEmpty(tagSOPInstance)) {
				named = append(named, ds)
			}
		}
		headers = named
	}
	if len(headers) == 0 {
		return nil, fmt.Errorf("pstate: the source has none of the images of %s", in.name)
	}
	return headers, nil
}

// resampledFrom is resampled of the headers of the input's images.
func (b *blender) resampledFrom(in *blendInput, headers []*dataset.Dataset) (*layer, error) {
	vol, err := volume.Assemble(headers, volume.Options{})
	if err != nil {
		return nil, fmt.Errorf("pstate: the series of %s: %w", in.name, err)
	}
	move, err := b.registration(in, headers[0].TextOrEmpty(tagFrameOfReference))
	if err != nil {
		return nil, err
	}
	grid := vol.Grid()
	frameOf := make([]int, grid.Slices)
	for k := range frameOf {
		frameOf[k] = k
	}
	if grid.Slices == 1 {
		// A series of one image is a slab its thickness thick: two copies
		// of it, half the thickness before and after its center.
		for r := 0; r < 3; r++ {
			grid.Affine[r][3] -= grid.Affine[r][2] / 2
		}
		grid.Slices, frameOf = 2, []int{0, 0}
	}
	grid.Affine = mul4(move, grid.Affine)
	first, last, ok, err := b.slab(grid)
	if err != nil {
		return nil, err
	}
	l := &layer{rgb: make([]float64, 3*b.rows*b.columns), pad: make([]bool, b.rows*b.columns)}
	if !ok {
		for i := range l.pad {
			l.pad[i] = true
		}
		return l, nil
	}
	slices := last - first + 1
	voxels, fits := pixelsize.Mul(int64(slices), int64(grid.Rows)*int64(grid.Columns))
	if !fits || voxels > b.limit {
		return nil, fmt.Errorf("pstate: %s passes through %d slices of %d by %d pixels of its series, more than the %d voxels read to resample it",
			in.name, slices, grid.Rows, grid.Columns, b.limit)
	}
	sub := grid
	sub.Slices = slices
	at := func(k int) float64 {
		if grid.SliceAt != nil {
			return grid.SliceAt[k]
		}
		return float64(k)
	}
	for r := 0; r < 3; r++ {
		sub.Affine[r][3] = grid.Affine[r][3] + grid.Affine[r][2]*at(first)
	}
	if grid.SliceAt != nil {
		sub.SliceAt = make([]float64, slices)
		for k := range sub.SliceAt {
			sub.SliceAt[k] = grid.SliceAt[first+k] - grid.SliceAt[first]
		}
	}
	per := grid.Rows * grid.Columns
	var channels [][]float32
	mask := make([]uint8, slices*per)
	// The instance last read, which holds the next slice too when it is a
	// multi-frame image.
	held, heldSource := (*dataset.Dataset)(nil), -1
	for k := 0; k < slices; k++ {
		f := vol.Frames[frameOf[first+k]]
		if f.Source != heldSource {
			uid := headers[f.Source].TextOrEmpty(tagSOPInstance)
			if held, err = b.src.Instance(in.study, in.series, uid); err != nil {
				return nil, fmt.Errorf("pstate: an image of %s: %w", in.name, err)
			}
			heldSource = f.Source
		}
		ds := held
		ch, shown, err := b.values(in, ds, f.Index)
		if err != nil {
			return nil, err
		}
		if len(ch[0]) != per {
			return nil, fmt.Errorf("pstate: an image of %s has %d pixels, where its series has %d", in.name, len(ch[0]), per)
		}
		if channels == nil {
			channels = make([][]float32, len(ch))
			for c := range channels {
				channels[c] = make([]float32, slices*per)
			}
		} else if len(ch) != len(channels) {
			return nil, fmt.Errorf("pstate: the images of %s are not all grayscale or all color", in.name)
		}
		for c := range ch {
			for i, v := range ch[c] {
				channels[c][k*per+i] = float32(v)
			}
		}
		for i := 0; i < per; i++ {
			if shown == nil || shown[i] {
				mask[k*per+i] = 1
			}
		}
	}
	values := make([][]float64, len(channels))
	for c := range channels {
		out, err := volume.Resample(sub, channels[c], b.target, volume.Trilinear)
		if err != nil {
			return nil, err
		}
		values[c] = make([]float64, len(out))
		for i, v := range out {
			values[c][i] = float64(v)
		}
	}
	inside, err := volume.Resample(sub, mask, b.target, volume.Nearest)
	if err != nil {
		return nil, err
	}
	shownOnGrid := make([]bool, len(inside))
	for i, v := range inside {
		shownOnGrid[i] = v != 0
	}
	return in.colored(values, shownOnGrid)
}

// referenced says whether the list names the instance.
func referenced(refs []derive.InstanceRef, instance string) bool {
	for _, r := range refs {
		if r.SOPInstanceUID == instance {
			return true
		}
	}
	return false
}

// slab is the first and last slice of the grid the frame shown passes
// through, with one more on either side, and false when it passes through
// none.
func (b *blender) slab(g volume.Grid) (first, last int, ok bool, err error) {
	inverse, err := g.Inverse()
	if err != nil {
		return 0, 0, false, err
	}
	dst := b.target.Affine()
	low, high := math.Inf(1), math.Inf(-1)
	for _, corner := range [][2]float64{{0, 0}, {float64(b.columns - 1), 0}, {0, float64(b.rows - 1)}, {float64(b.columns - 1), float64(b.rows - 1)}} {
		var p [4]float64
		for r := 0; r < 4; r++ {
			p[r] = dst[r][0]*corner[0] + dst[r][1]*corner[1] + dst[r][3]
		}
		z := inverse[2][0]*p[0] + inverse[2][1]*p[1] + inverse[2][2]*p[2] + inverse[2][3]
		low, high = math.Min(low, z), math.Max(high, z)
	}
	at := func(k int) float64 {
		if g.SliceAt != nil {
			return g.SliceAt[k]
		}
		return float64(k)
	}
	const near = 1e-6
	if high < at(0)-near || low > at(g.Slices-1)+near {
		return 0, 0, false, nil
	}
	first, last = 0, g.Slices-1
	for k := 0; k < g.Slices; k++ {
		if at(k) <= low {
			first = k
		}
	}
	for k := g.Slices - 1; k >= 0; k-- {
		if at(k) >= high {
			last = k
		}
	}
	return max(first-1, 0), min(last+1, g.Slices-1), true, nil
}

// mul4 is the affine matrix m times a.
func mul4(m registration.Matrix, a [4][4]float64) [4][4]float64 {
	var out [4][4]float64
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			for k := 0; k < 4; k++ {
				out[i][j] += m[4*i+k] * a[k][j]
			}
		}
	}
	return out
}

// registration is the matrix that takes a point of the input's Frame of
// Reference, from, to the one of the image shown: through the Frame of
// Reference the state registers its inputs into, or the shown image's,
// or one a registration it references registers into, the first of these
// both can be taken to.
func (b *blender) registration(in *blendInput, from string) (registration.Matrix, error) {
	// The grid's own registrations: those of the input it is, none for a
	// grid of no input.
	var shown []derive.InstanceRef
	if b.plan.display >= 0 {
		shown = b.plan.inputs[b.plan.display].registrations
	}
	var loaded []*loadedRegistration
	for _, list := range [][]derive.InstanceRef{in.registrations, shown} {
		for _, ref := range list {
			r, err := b.loadRegistration(ref)
			if err != nil {
				return registration.Matrix{}, err
			}
			loaded = append(loaded, r)
		}
	}
	candidates := []string{b.plan.common}
	if b.plan.common == "" {
		candidates = []string{b.frameOfRef}
		for _, r := range loaded {
			candidates = append(candidates, r.target)
		}
	}
	mine, theirs := b.loadedFor(in.registrations), b.loadedFor(shown)
	for _, common := range candidates {
		if common == "" {
			continue
		}
		toCommon, ok := into(common, from, mine)
		if !ok {
			continue
		}
		shownToCommon, ok := into(common, b.frameOfRef, theirs)
		if !ok {
			continue
		}
		back, ok := shownToCommon.Inverse()
		if !ok {
			return registration.Matrix{}, errors.New("pstate: the registration of the image shown cannot be inverted")
		}
		return back.Mul(toCommon), nil
	}
	if from == "" || b.frameOfRef == "" {
		return registration.Matrix{}, fmt.Errorf("pstate: %s or the image shown has no Frame of Reference UID, so they cannot be placed together (PS3.3 C.11.14)", in.name)
	}
	return registration.Matrix{}, fmt.Errorf("pstate: %s is in Frame of Reference %s and the image shown in %s, and no Spatial Registration the state references relates them (PS3.3 C.11.14)",
		in.name, from, b.frameOfRef)
}

// loadedFor is the registrations of the list, read before.
func (b *blender) loadedFor(list []derive.InstanceRef) []*loadedRegistration {
	var out []*loadedRegistration
	for _, ref := range list {
		out = append(out, b.registrations[ref.SOPInstanceUID])
	}
	return out
}

// into is the matrix from a Frame of Reference to the common one: that of a
// registration into it, or the identity when they are the same.
func into(common, from string, list []*loadedRegistration) (registration.Matrix, bool) {
	for _, r := range list {
		if r.target != common {
			continue
		}
		if m, ok := r.from[from]; ok {
			return m, true
		}
	}
	if from != "" && from == common {
		return registration.Identity, true
	}
	return registration.Matrix{}, false
}

// loadRegistration reads a Spatial Registration the state references.
func (b *blender) loadRegistration(ref derive.InstanceRef) (*loadedRegistration, error) {
	if r, ok := b.registrations[ref.SOPInstanceUID]; ok {
		return r, nil
	}
	if ref.SOPClassUID == registration.DeformableSpatialRegistrationStorage {
		return nil, errors.New("pstate: the state references a Deformable Spatial Registration, which is not applied")
	}
	ds, err := b.src.Instance("", "", ref.SOPInstanceUID)
	if err != nil {
		return nil, fmt.Errorf("pstate: the Spatial Registration %s: %w", ref.SOPInstanceUID, err)
	}
	if ds.TextOrEmpty(tagSOPClass) == registration.DeformableSpatialRegistrationStorage {
		return nil, errors.New("pstate: the state references a Deformable Spatial Registration, which is not applied")
	}
	sr, err := registration.ReadSpatialRegistration(ds)
	if err != nil {
		return nil, fmt.Errorf("pstate: the Spatial Registration %s: %w", ref.SOPInstanceUID, err)
	}
	r := &loadedRegistration{target: ds.TextOrEmpty(tagFrameOfReference), from: map[string]registration.Matrix{}}
	for _, item := range sr.Registrations {
		m := item.Matrix()
		if m[12] != 0 || m[13] != 0 || m[14] != 0 || m[15] != 1 {
			return nil, fmt.Errorf("pstate: the Spatial Registration %s has a matrix whose last row is not 0 0 0 1 (PS3.3 C.20.2.1.1)", ref.SOPInstanceUID)
		}
		r.from[item.FrameOfReferenceUID] = m
	}
	b.registrations[ref.SOPInstanceUID] = r
	return r, nil
}

// values renders frame f, counted from 0, of an image of the input through
// its Modality and VOI LUT and no Presentation LUT (PS3.4 N.2.4.1): one
// channel of 0 to 1 for a grayscale image, three for a color one; and which
// pixels its thresholds show, nil for all.
func (b *blender) values(in *blendInput, ds *dataset.Dataset, f int) ([][]float64, []bool, error) {
	ropts := &dataset.RenderOptions{StoredRange: true, Warn: b.warn}
	work, err := withLUTs(ds, in.modality, voiAmong(in.vois, ds.TextOrEmpty(tagSOPInstance), f+1), ropts)
	if err != nil {
		return nil, nil, err
	}
	work.Remove(tagPresLUTSeq)
	w := &writer{ds: work}
	w.set(work, tagPresLUTShape, dataelem.CS, "IDENTITY")
	if w.err != nil {
		return nil, nil, w.err
	}
	im, err := work.RenderFrame(f, ropts)
	if err != nil {
		return nil, nil, fmt.Errorf("pstate: an image of %s: %w", in.name, err)
	}
	r := im.Bounds()
	n := r.Dx() * r.Dy()
	var ch [][]float64
	switch v := im.(type) {
	case *image.Gray:
		ch = [][]float64{make([]float64, n)}
		for i, g := range v.Pix[:n] {
			ch[0][i] = float64(g) / 255
		}
	default:
		if in.grayscale {
			return nil, nil, fmt.Errorf("pstate: the %s images are color; a Blending state blends grayscale images (PS3.4 N.2.4)", in.name)
		}
		ch = [][]float64{make([]float64, n), make([]float64, n), make([]float64, n)}
		for i := 0; i < n; i++ {
			c := color.NRGBAModel.Convert(im.At(r.Min.X+i%r.Dx(), r.Min.Y+i/r.Dx())).(color.NRGBA)
			ch[0][i], ch[1][i], ch[2][i] = float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
		}
	}
	if len(in.thresholds) == 0 {
		return ch, nil, nil
	}
	stored, err := ds.StoredValues(f)
	if err != nil {
		return nil, nil, fmt.Errorf("pstate: the stored values of an image of %s: %w", in.name, err)
	}
	if len(stored) != n {
		return nil, nil, fmt.Errorf("pstate: the thresholds of %s are for a grayscale image", in.name)
	}
	shown := make([]bool, n)
	for i, v := range stored {
		for _, t := range in.thresholds {
			ok, err := t.shows(v)
			if err != nil {
				return nil, nil, fmt.Errorf("pstate: %s: %w", in.name, err)
			}
			if ok {
				shown[i] = true
				break
			}
		}
	}
	return ch, shown, nil
}

// shows says whether the threshold shows a stored value (PS3.3
// C.11.33.1.2).
func (t Threshold) shows(v float64) (bool, error) {
	one := len(t.Values) == 1
	two := len(t.Values) == 2
	switch t.Type {
	case "RANGE_INCL":
		return two && v >= t.Values[0] && v <= t.Values[1], need(two, t)
	case "RANGE_EXCL":
		return two && v > t.Values[0] && v < t.Values[1], need(two, t)
	case "GREATER_OR_EQUAL":
		return one && v >= t.Values[0], need(one, t)
	case "LESS_OR_EQUAL":
		return one && v <= t.Values[0], need(one, t)
	case "GREATER_THAN":
		return one && v > t.Values[0], need(one, t)
	case "LESS_THAN":
		return one && v < t.Values[0], need(one, t)
	}
	return false, fmt.Errorf("a Threshold Type of %q (PS3.3 C.11.33.1.2)", t.Type)
}

func need(ok bool, t Threshold) error {
	if ok {
		return nil
	}
	return fmt.Errorf("a %s threshold with %d values (PS3.3 C.11.33.1.2)", t.Type, len(t.Values))
}

// colored makes the input's values RGB: a grayscale input through its
// palette, the VOI output range, 0 to 1, scaled to the table's entries and
// the entries to 0 to 1 by their bits (PS3.4 N.2.4.2), or R = G = B.
func (in *blendInput) colored(ch [][]float64, shown []bool) (*layer, error) {
	n := len(ch[0])
	l := &layer{rgb: make([]float64, 3*n), pad: make([]bool, n)}
	for i, s := range shown {
		l.pad[i] = !s
	}
	if len(ch) == 3 {
		for i := 0; i < n; i++ {
			l.rgb[3*i], l.rgb[3*i+1], l.rgb[3*i+2] = ch[0][i], ch[1][i], ch[2][i]
		}
		return l, nil
	}
	tables := []*LUT{}
	if p := in.palette; p != nil {
		tables = []*LUT{&p.Red, &p.Green, &p.Blue}
		for _, t := range tables {
			if len(t.Data) == 0 {
				return nil, fmt.Errorf("pstate: the palette of %s has an empty table", in.name)
			}
		}
	}
	for i, v := range ch[0] {
		if len(tables) == 0 {
			l.rgb[3*i], l.rgb[3*i+1], l.rgb[3*i+2] = v, v, v
			continue
		}
		for c, t := range tables {
			l.rgb[3*i+c] = t.normalized(v)
		}
	}
	return l, nil
}

// normalized is the entry of a palette table for v, 0 to 1 across its
// entries, as 0 to 1 by its bits.
func (l *LUT) normalized(v float64) float64 {
	i := int(math.Round(math.Min(1, math.Max(0, v)) * float64(len(l.Data)-1)))
	bits := l.Bits
	if bits < 1 || bits > 16 {
		bits = 16
	}
	return float64(l.Data[i]) / float64(int(1)<<bits-1)
}
