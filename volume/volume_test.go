package volume_test

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

func add(t *testing.T, ds *dataset.Dataset, g, e uint16, vr dataelem.VR, value any) {
	t.Helper()
	ds.Remove(tag.New(g, e))
	if err := ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, value)); err != nil {
		t.Fatal(err)
	}
}

func us(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }

func padded(s string) []byte {
	if len(s)%2 == 1 {
		s += " "
	}
	return []byte(s)
}

// geometry describes one slice of a synthetic series.
type geometry struct {
	rows, columns int
	position      [3]float64
	orientation   string
	spacing       string
	tilt          string
}

func (g geometry) at(z float64) geometry {
	g.position = [3]float64{0, 0, z}
	return g
}

func axial() geometry {
	return geometry{rows: 4, columns: 5, orientation: `1\0\0\0\1\0`, spacing: `0.5\0.5`}
}

func positionText(p [3]float64) string { return fmt.Sprintf(`%g\%g\%g`, p[0], p[1], p[2]) }

// image is a data set of one slice, as a file of its own.
func image(t *testing.T, g geometry) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	add(t, ds, 0x0028, 0x0010, dataelem.US, us(uint16(g.rows)))
	add(t, ds, 0x0028, 0x0011, dataelem.US, us(uint16(g.columns)))
	if g.orientation != "" {
		add(t, ds, 0x0020, 0x0037, dataelem.DS, padded(g.orientation))
	}
	if g.spacing != "" {
		add(t, ds, 0x0028, 0x0030, dataelem.DS, padded(g.spacing))
	}
	if g.position != [3]float64{} || g.rows != 0 {
		add(t, ds, 0x0020, 0x0032, dataelem.DS, padded(positionText(g.position)))
	}
	if g.tilt != "" {
		add(t, ds, 0x0018, 0x1120, dataelem.DS, padded(g.tilt))
	}
	return ds
}

// series makes an image at each z.
func series(t *testing.T, zs ...float64) []*dataset.Dataset {
	t.Helper()
	var out []*dataset.Dataset
	for _, z := range zs {
		out = append(out, image(t, axial().at(z)))
	}
	return out
}

func sources(v *volume.Volume) []int {
	var out []int
	for _, f := range v.Frames {
		out = append(out, f.Source)
	}
	return out
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAssembleInOrderShuffledAndReversed(t *testing.T) {
	v, err := volume.Assemble(series(t, 0, 2.5, 5, 7.5, 10), volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !equal(sources(v), []int{0, 1, 2, 3, 4}) || v.Spacing != 2.5 || v.Rows != 4 || v.Columns != 5 ||
		v.PixelSpacing != [2]float64{0.5, 0.5} || v.Normal != [3]float64{0, 0, 1} {
		t.Errorf("in order: %+v", v)
	}
	if v.Frames[4].Offset != 10 || v.Frames[0].Offset != 0 {
		t.Errorf("offsets %v", v.Frames)
	}

	// Shuffled: the files come in any order, the stack does not.
	v, err = volume.Assemble(series(t, 7.5, 0, 10, 5, 2.5), volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !equal(sources(v), []int{1, 4, 3, 0, 2}) {
		t.Errorf("shuffled: stack order of the sources is %v", sources(v))
	}

	// Descending along z in the files.
	v, err = volume.Assemble(series(t, 10, 7.5, 5, 2.5, 0), volume.Options{})
	if err != nil || !equal(sources(v), []int{4, 3, 2, 1, 0}) {
		t.Errorf("descending: %v, %v", v, err)
	}

	// A reversed normal: rows along x and columns along -y make the normal
	// -z, so the stack runs toward lower z.
	flipped := axial()
	flipped.orientation = `1\0\0\0\-1\0`
	var flippedSeries []*dataset.Dataset
	for _, z := range []float64{0, 2.5, 5} {
		flippedSeries = append(flippedSeries, image(t, flipped.at(z)))
	}
	v, err = volume.Assemble(flippedSeries, volume.Options{})
	if err != nil || v.Normal != [3]float64{0, 0, -1} || !equal(sources(v), []int{2, 1, 0}) {
		t.Errorf("reversed normal: %+v, %v", v, err)
	}

	// One slice is a stack of one.
	v, err = volume.Assemble(series(t, 3), volume.Options{})
	if err != nil || len(v.Frames) != 1 || v.Spacing != 0 {
		t.Errorf("one slice: %+v, %v", v, err)
	}
}

func TestAssembleRefusals(t *testing.T) {
	tilted := axial()
	tilted.tilt = "15"
	// Slices whose tilt differs from one another, and a slice that leaves the
	// line the others are stacked along, are irregular; a stack of one tilt on
	// one line is not (TestAssembleAcceptsAGantryTiltedStack).
	wobble := series(t, 0, 2, 4, 6)
	for i, ds := range wobble {
		x := []float64{0, 0.8, 1.6, 1.9}[i]
		add(t, ds, 0x0020, 0x0032, dataelem.DS, padded(fmt.Sprintf(`%g\0\%g`, x, float64(i)*2)))
	}
	mixedRows := series(t, 0, 2, 4)
	add(t, mixedRows[1], 0x0028, 0x0010, dataelem.US, us(9))
	mixedSpacing := series(t, 0, 2, 4)
	add(t, mixedSpacing[2], 0x0028, 0x0030, dataelem.DS, padded(`0.5\0.6`))
	mixedOrientation := series(t, 0, 2, 4)
	add(t, mixedOrientation[1], 0x0020, 0x0037, dataelem.DS, padded(`0\1\0\1\0\0`))
	noPosition := series(t, 0, 2, 4)
	noPosition[1].Remove(tag.New(0x0020, 0x0032))
	noOrientation := series(t, 0, 2, 4)
	noOrientation[2].Remove(tag.New(0x0020, 0x0037))
	noSpacing := series(t, 0, 2, 4)
	noSpacing[0].Remove(tag.New(0x0028, 0x0030))
	noSize := series(t, 0, 2, 4)
	noSize[0].Remove(tag.New(0x0028, 0x0011))
	skewedAxes := series(t, 0, 2)
	add(t, skewedAxes[0], 0x0020, 0x0037, dataelem.DS, padded(`1\0\0\1\1\0`))
	add(t, skewedAxes[1], 0x0020, 0x0037, dataelem.DS, padded(`1\0\0\1\1\0`))

	cases := []struct {
		name   string
		series []*dataset.Dataset
		kind   volume.ErrorKind
	}{
		{"a tilt that differs between slices", []*dataset.Dataset{image(t, tilted.at(0)), image(t, axial().at(2))}, volume.KindTilt},
		{"a slice off the line of the others", wobble, volume.KindTilt},
		{"mixed rows", mixedRows, volume.KindMixedGeometry},
		{"mixed pixel spacing", mixedSpacing, volume.KindMixedGeometry},
		{"mixed orientation", mixedOrientation, volume.KindMixedGeometry},
		{"two slices at one position", series(t, 0, 2, 2, 4), volume.KindDuplicatePosition},
		{"no position", noPosition, volume.KindMissingGeometry},
		{"no orientation", noOrientation, volume.KindMissingGeometry},
		{"no pixel spacing", noSpacing, volume.KindMissingGeometry},
		{"no columns", noSize, volume.KindMissingGeometry},
		{"axes that are not perpendicular", skewedAxes, volume.KindMissingGeometry},
		{"nothing", nil, volume.KindNoSlices},
	}
	for _, c := range cases {
		v, err := volume.Assemble(c.series, volume.Options{})
		var refused *volume.Error
		if v != nil || !errors.As(err, &refused) || refused.Kind != c.kind || !volume.IsKind(err, c.kind) {
			t.Errorf("%s: %v, %v; want a refusal of kind %v", c.name, v, err, c.kind)
			continue
		}
		if refused.Kind.String() == "unknown" || refused.Error() == "" {
			t.Errorf("%s: %v", c.name, refused)
		}
	}
	// The refusal says which data set it is about.
	_, err := volume.Assemble(noPosition, volume.Options{})
	var refused *volume.Error
	if !errors.As(err, &refused) || refused.Source != 1 {
		t.Errorf("a slice without a position: %+v", refused)
	}
}

// TestAssembleTolerance: the tolerance decides what is even; a slice 0.004 mm
// off its place is the stack's for the default, and not for a tighter one.
func TestAssembleTolerance(t *testing.T) {
	jitter := series(t, 0, 2, 4.004, 6)
	if _, err := volume.Assemble(jitter, volume.Options{}); err != nil {
		t.Errorf("a jitter of 0.004 mm under the default: %v", err)
	}
	if v, err := volume.Assemble(jitter, volume.Options{SpacingTolerance: 0.001}); err != nil || v.Regular {
		t.Errorf("a jitter of 0.004 mm under 0.001 is not regular, and is one volume: %v, %v", v, err)
	}
	if _, err := volume.Assemble(series(t, 0, 2, 4, 6.6), volume.Options{SpacingTolerance: 1}); err != nil {
		t.Errorf("a step of 2.6 mm among 2s under a tolerance of 1: %v", err)
	}
	// A tilt that differs by one degree between slices is refused by the
	// default, and not by a tolerance of two.
	tilted := axial()
	tilted.tilt = "1"
	two := []*dataset.Dataset{image(t, tilted.at(0)), image(t, axial().at(2))}
	if !volume.IsKind(func() error { _, err := volume.Assemble(two, volume.Options{}); return err }(), volume.KindTilt) {
		t.Error("a tilt of 1 degree was accepted")
	}
	if _, err := volume.Assemble(two, volume.Options{AngleTolerance: 2}); err != nil {
		t.Errorf("a tilt of 1 degree under a tolerance of 2: %v", err)
	}
}

// functionalGroup is an item holding one sequence item of its own.
func functionalGroup(t *testing.T, sequenceTag tag.Tag, inner *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	group := dataset.NewDataset()
	if err := group.Add(dataelem.NewDataElement(sequenceTag, dataelem.SQ, sequence.NewFromItems(inner))); err != nil {
		t.Fatal(err)
	}
	return group
}

func positionGroup(t *testing.T, z float64) *dataset.Dataset {
	inner := dataset.NewDataset()
	add(t, inner, 0x0020, 0x0032, dataelem.DS, padded(positionText([3]float64{0, 0, z})))
	return functionalGroup(t, tag.New(0x0020, 0x9113), inner)
}

func orientationGroup(t *testing.T) *dataset.Dataset {
	inner := dataset.NewDataset()
	add(t, inner, 0x0020, 0x0037, dataelem.DS, padded(`1\0\0\0\1\0`))
	return functionalGroup(t, tag.New(0x0020, 0x9116), inner)
}

func measuresGroup(t *testing.T) *dataset.Dataset {
	inner := dataset.NewDataset()
	add(t, inner, 0x0028, 0x0030, dataelem.DS, padded(`0.5\0.5`))
	return functionalGroup(t, tag.New(0x0028, 0x9110), inner)
}

// merge puts the sequences of several groups in one item.
func merge(t *testing.T, groups ...*dataset.Dataset) *dataset.Dataset {
	t.Helper()
	out := dataset.NewDataset()
	for _, g := range groups {
		for _, tg := range []tag.Tag{tag.New(0x0020, 0x9113), tag.New(0x0020, 0x9116), tag.New(0x0028, 0x9110)} {
			if elem, ok := g.Get(tg); ok {
				if err := out.Add(elem); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return out
}

// enhanced is a multi-frame image with a frame at each z. shared says which
// groups are in the Shared Functional Groups, and the rest are per frame.
func enhanced(t *testing.T, zs []float64, sharedOrientation, sharedMeasures bool) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	add(t, ds, 0x0028, 0x0010, dataelem.US, us(4))
	add(t, ds, 0x0028, 0x0011, dataelem.US, us(5))
	add(t, ds, 0x0028, 0x0008, dataelem.IS, padded(fmt.Sprint(len(zs))))
	var frames []sequence.Item
	for _, z := range zs {
		groups := []*dataset.Dataset{positionGroup(t, z)}
		if !sharedOrientation {
			groups = append(groups, orientationGroup(t))
		}
		if !sharedMeasures {
			groups = append(groups, measuresGroup(t))
		}
		frames = append(frames, merge(t, groups...))
	}
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x5200, 0x9230), dataelem.SQ, sequence.NewFromItems(frames...))); err != nil {
		t.Fatal(err)
	}
	var shared []*dataset.Dataset
	if sharedOrientation {
		shared = append(shared, orientationGroup(t))
	}
	if sharedMeasures {
		shared = append(shared, measuresGroup(t))
	}
	if len(shared) > 0 {
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x5200, 0x9229), dataelem.SQ, sequence.NewFromItems(merge(t, shared...)))); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

// TestAssembleEnhancedMultiFrame: the frames of one Enhanced or Legacy
// Converted image are the slices, their positions per frame and their
// orientation and pixel measures shared or per frame; frames given in any
// order are stacked in the right one, and a file of such frames may be
// stacked with others.
func TestAssembleEnhancedMultiFrame(t *testing.T) {
	zs := []float64{6, 0, 3, 9}
	for _, c := range []struct {
		name                       string
		sharedOrientation, sharedM bool
	}{
		{"orientation and measures shared", true, true},
		{"everything per frame", false, false},
		{"orientation shared only", true, false},
		{"measures shared only", false, true},
	} {
		v, err := volume.Assemble([]*dataset.Dataset{enhanced(t, zs, c.sharedOrientation, c.sharedM)}, volume.Options{})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var indexes []int
		for _, f := range v.Frames {
			indexes = append(indexes, f.Index)
			if f.Source != 0 {
				t.Errorf("%s: source %d", c.name, f.Source)
			}
		}
		if !equal(indexes, []int{1, 2, 0, 3}) || v.Spacing != 3 || v.PixelSpacing != [2]float64{0.5, 0.5} {
			t.Errorf("%s: frames %v, spacing %g", c.name, indexes, v.Spacing)
		}
	}

	// Frames of one file and slices of others, in one stack.
	mixed := []*dataset.Dataset{enhanced(t, []float64{0, 2}, true, true), image(t, axial().at(4)), image(t, axial().at(6))}
	v, err := volume.Assemble(mixed, volume.Options{})
	if err != nil || len(v.Frames) != 4 || !equal(sources(v), []int{0, 0, 1, 2}) {
		t.Errorf("an enhanced image with single images: %+v, %v", v, err)
	}

	// A frame with no position of its own or a shared one is refused.
	broken := enhanced(t, []float64{0, 2}, true, true)
	perFrame, _ := broken.Get(tag.New(0x5200, 0x9230))
	seq := perFrame.GetValue().(*sequence.Sequence)
	item, _ := seq.Get(1)
	item.(*dataset.Dataset).Remove(tag.New(0x0020, 0x9113))
	if _, err := volume.Assemble([]*dataset.Dataset{broken}, volume.Options{}); !volume.IsKind(err, volume.KindMissingGeometry) {
		t.Errorf("a frame with no position: %v", err)
	}

	// A gap among the frames makes the stack irregular, as in files.
	if v, err := volume.Assemble([]*dataset.Dataset{enhanced(t, []float64{0, 2, 4, 8}, true, true)}, volume.Options{}); err != nil || v.Regular {
		t.Errorf("a gap among frames: %v, %v", v, err)
	}

	// Gantry tilt in the CT Acquisition Details of the shared groups.
	tilted := enhanced(t, []float64{0, 2}, true, true)
	details := dataset.NewDataset()
	add(t, details, 0x0018, 0x1120, dataelem.DS, padded("12"))
	sharedElem, _ := tilted.Get(tag.New(0x5200, 0x9229))
	sharedItem, _ := sharedElem.GetValue().(*sequence.Sequence).Get(0)
	if err := sharedItem.(*dataset.Dataset).Add(dataelem.NewDataElement(tag.New(0x0018, 0x9301), dataelem.SQ, sequence.NewFromItems(details))); err != nil {
		t.Fatal(err)
	}
	if v, err := volume.Assemble([]*dataset.Dataset{tilted}, volume.Options{}); err != nil || v.Sheared {
		t.Errorf("a tilt in the shared groups, the frames stacked along their normal: %v, %v", v, err)
	}
}

func TestAssembleReportsPixelPadding(t *testing.T) {
	s := series(t, 0, 2, 4)
	if v, err := volume.Assemble(s, volume.Options{}); err != nil || v.Padding != nil {
		t.Errorf("no padding declared: %+v, %v", v, err)
	}
	for _, ds := range s {
		add(t, ds, 0x0028, 0x0103, dataelem.US, us(1))
		add(t, ds, 0x0028, 0x0120, dataelem.SS, []byte{0x00, 0xF8}) // -2048 as a signed 16 bit value
		add(t, ds, 0x0028, 0x0121, dataelem.SS, []byte{0x00, 0xFC}) // -1024
	}
	v, err := volume.Assemble(s, volume.Options{})
	if err != nil || v.Padding == nil || v.Padding.Value != -2048 || v.Padding.RangeLimit == nil || *v.Padding.RangeLimit != -1024 {
		t.Fatalf("padding: %+v, %v", v, err)
	}
	// Unsigned.
	u := series(t, 0, 2)
	for _, ds := range u {
		add(t, ds, 0x0028, 0x0103, dataelem.US, us(0))
		add(t, ds, 0x0028, 0x0120, dataelem.US, []byte{0xFF, 0xFF})
	}
	if v, err := volume.Assemble(u, volume.Options{}); err != nil || v.Padding == nil || v.Padding.Value != 65535 || v.Padding.RangeLimit != nil {
		t.Errorf("unsigned padding: %+v, %v", v.Padding, err)
	}
	// Slices that disagree.
	add(t, s[1], 0x0028, 0x0120, dataelem.SS, []byte{0x01, 0x00})
	if _, err := volume.Assemble(s, volume.Options{}); !volume.IsKind(err, volume.KindMixedGeometry) {
		t.Errorf("padding that differs: %v", err)
	}
}

func TestReadFrameInStackOrder(t *testing.T) {
	v, err := volume.Assemble(series(t, 4, 0, 2), volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	read := func(source, frame int) ([]byte, error) { return []byte{byte(source), byte(frame)}, nil }
	for i, want := range []byte{1, 2, 0} {
		got, err := v.ReadFrame(read, i)
		if err != nil || got[0] != want {
			t.Errorf("slice %d: %v, %v; want data set %d", i, got, err, want)
		}
	}
	if _, err := v.ReadFrame(read, 3); err == nil {
		t.Error("a slice past the end was read")
	}
}

// TestOffsetsAreAlongAUnitNormal: direction cosines that are 1.0004 long, which
// the check of the orientation allows, give a normal of length one all the
// same, so a stack of slices 2.5 mm apart reads as 2.5 mm apart.
func TestOffsetsAreAlongAUnitNormal(t *testing.T) {
	g := axial()
	g.orientation = `1.0004\0\0\0\1.0004\0`
	var series []*dataset.Dataset
	for _, z := range []float64{0, 2.5, 5, 7.5, 10} {
		series = append(series, image(t, g.at(z)))
	}
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if length := v.Normal[0]*v.Normal[0] + v.Normal[1]*v.Normal[1] + v.Normal[2]*v.Normal[2]; math.Abs(length-1) > 1e-12 {
		t.Errorf("the normal %v is not of length one", v.Normal)
	}
	if math.Abs(v.Spacing-2.5) > 1e-9 || math.Abs(v.Frames[4].Offset-10) > 1e-9 {
		t.Errorf("spacing %g, last offset %g; want 2.5 and 10", v.Spacing, v.Frames[4].Offset)
	}
}

// TestAssembleReadsValuesHeldAsAnyGoType: a slice built in memory holds its
// numbers as Go numbers, whatever type the program reached for. Rows and
// Pixel Padding Value read only a few of those types, and a position, an
// orientation or a spacing held as float32 or int read as absent, so the same
// series was refused or assembled by how it was built (dataelem.Bytes is the
// one reader of a held value).
func TestAssembleReadsValuesHeldAsAnyGoType(t *testing.T) {
	s := series(t, 0, 2, 4)
	for i, ds := range s {
		add(t, ds, 0x0028, 0x0010, dataelem.US, int64(4))
		add(t, ds, 0x0028, 0x0011, dataelem.US, uint8(5))
		add(t, ds, 0x0020, 0x0037, dataelem.DS, []float32{1, 0, 0, 0, 1, 0})
		add(t, ds, 0x0028, 0x0030, dataelem.DS, []float64{0.5, 0.5})
		add(t, ds, 0x0020, 0x0032, dataelem.DS, []int{0, 0, 2 * i})
		add(t, ds, 0x0028, 0x0103, dataelem.US, uint64(1))
		add(t, ds, 0x0028, 0x0120, dataelem.SS, int32(-2048))
	}
	v, err := volume.Assemble(s, volume.Options{})
	if err != nil {
		t.Fatalf("a series held as Go numbers is refused: %v", err)
	}
	if v.Padding == nil || v.Padding.Value != -2048 {
		t.Errorf("padding: %+v", v.Padding)
	}
	if got := sources(v); !equal(got, []int{0, 1, 2}) {
		t.Errorf("order %v", got)
	}
}

// TestPlaneOfReadsOneImageOrFrame: the position, orientation, pixel spacing and
// size of an image of its own, or of one frame of an enhanced image, by the same
// reading Assemble uses.
func TestPlaneOfReadsOneImageOrFrame(t *testing.T) {
	g := axial().at(7.5)
	p, err := volume.PlaneOf(image(t, g), 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Position != [3]float64{0, 0, 7.5} || p.Orientation != [6]float64{1, 0, 0, 0, 1, 0} ||
		p.PixelSpacing != [2]float64{0.5, 0.5} || p.Rows != 4 || p.Columns != 5 {
		t.Errorf("plane %+v", p)
	}
	if _, err := volume.PlaneOf(image(t, g), 1); err == nil {
		t.Error("frame 1 of an image of one frame was found")
	}
	e := enhanced(t, []float64{0, 2, 4}, true, true)
	p, err = volume.PlaneOf(e, 2)
	if err != nil || p.Position[2] != 4 {
		t.Errorf("frame 2: %+v %v", p, err)
	}
	if _, err := volume.PlaneOf(e, 3); err == nil {
		t.Error("frame 3 of 3 was found")
	}
	if _, err := volume.PlaneOf(dataset.NewDataset(), 0); !volume.IsKind(err, volume.KindMissingGeometry) {
		t.Errorf("a data set with no geometry: %v", err)
	}
}

// TestAssembleAcceptsUnequalGaps: slices on one line at unequal distances are one
// volume. The exact offsets, the intervals and Regular say so, Spacing is not
// given as the distance between slices, and a regular stack says it is regular.
func TestAssembleAcceptsUnequalGaps(t *testing.T) {
	for name, zs := range map[string][]float64{
		"a slice missing":        {0, 2, 4, 8, 10},
		"spacing that changes":   {0, 2, 4, 6.6, 8.6},
		"two lengths of spacing": {0, 1, 2, 7, 12, 13},
		"a single large gap":     {0, 1, 100},
	} {
		shuffled := series(t, zs...)
		shuffled[0], shuffled[len(shuffled)-1] = shuffled[len(shuffled)-1], shuffled[0]
		v, err := volume.Assemble(shuffled, volume.Options{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if v.Regular || v.Spacing != 0 || len(v.Frames) != len(zs) || len(v.Intervals) != len(zs)-1 {
			t.Errorf("%s: regular %v, spacing %g, %d frames, intervals %v", name, v.Regular, v.Spacing, len(v.Frames), v.Intervals)
			continue
		}
		for k, z := range zs {
			if math.Abs(v.Frames[k].Offset-z) > 1e-9 || math.Abs(v.Frames[k].Position[2]-z) > 1e-9 {
				t.Errorf("%s: slice %d at %v, want %g", name, k, v.Frames[k], z)
			}
			if k > 0 && math.Abs(v.Intervals[k-1]-(z-zs[k-1])) > 1e-9 {
				t.Errorf("%s: interval %d is %g, want %g", name, k-1, v.Intervals[k-1], z-zs[k-1])
			}
		}
		if g := v.Grid(); len(g.SliceAt) != len(zs) {
			t.Errorf("%s: the grid has no slice positions: %v", name, g.SliceAt)
		}
	}
	regular, err := volume.Assemble(series(t, 0, 2, 4, 6), volume.Options{})
	if err != nil || !regular.Regular || regular.Spacing != 2 || len(regular.Intervals) != 3 || regular.Grid().SliceAt != nil {
		t.Errorf("a regular stack: %+v, %v", regular, err)
	}
	one, err := volume.Assemble(series(t, 5), volume.Options{})
	if err != nil || !one.Regular || len(one.Intervals) != 0 {
		t.Errorf("a stack of one: %+v, %v", one, err)
	}
	// What is not one volume is still refused.
	dup := series(t, 0, 2, 2, 5)
	if _, err := volume.Assemble(dup, volume.Options{}); !volume.IsKind(err, volume.KindDuplicatePosition) {
		t.Errorf("two slices at one position: %v", err)
	}
}
