package seg_test

import (
	"bytes"
	"errors"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// masksBySource reads a segmentation back and cuts the plane of the segment on
// every source: by SOP Instance UID, the way a consumer asks.
func masksBySource(t testing.TB, ds *dataset.Dataset, sources []*dataset.Dataset, segment int) map[string][]byte {
	t.Helper()
	s, err := seg.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Pixels(ds)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, src := range sources {
		mask, _, err := p.Mask(segment, seg.SourceFrame{SOPInstanceUID: sopUID(src)})
		if err != nil {
			t.Fatal(err)
		}
		out[sopUID(src)] = mask
	}
	return out
}

// TestNewWritesTheMarkAndReadsBackWhereItWas: the asymmetric L on slices 4, 5
// and 6 of the series comes back on those slices, by the SOP Instance UID each
// frame names, and on no other.
func TestNewWritesTheMarkAndReadsBackWhereItWas(t *testing.T) {
	sources := mrSeries(t)
	ds, err := seg.New(sources, lPlanes(sources), baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != seg.Binary || s.SOPClassUID != seg.SegmentationStorage || s.Rows != mrRows || s.Columns != mrCols || s.BitsAllocated != 1 {
		t.Errorf("read %+v", s)
	}
	if len(s.Segments) != 1 || s.Segments[0].Label != "Lesion" || s.Segments[0].PropertyType.Value != "4147007" || s.Segments[0].Algorithm != seg.Manual {
		t.Errorf("segments %+v", s.Segments)
	}
	if s.SegmentsOverlap != "NO" || s.Organization != "3D" || s.FrameOfReferenceUID != "1.2.826.0.1.3680043.8.498.4" {
		t.Errorf("overlap %q organization %q frame of reference %q", s.SegmentsOverlap, s.Organization, s.FrameOfReferenceUID)
	}
	if len(s.ReferencedSeries) != mrSlices {
		t.Errorf("%d referenced instances, want %d", len(s.ReferencedSeries), mrSlices)
	}
	if len(s.Frames) != 3 {
		t.Fatalf("%d frames, want the 3 that are not empty", len(s.Frames))
	}
	for i, k := range []int{4, 5, 6} {
		f := s.Frames[i]
		if f.Segment != 1 || len(f.Sources) != 1 || f.Sources[0].SOPInstanceUID != sopUID(sources[k]) || f.MappedBy != seg.MappedByReference {
			t.Errorf("frame %d: %+v, want source %s", i+1, f, sopUID(sources[k]))
		}
		if f.Position == nil || math.Abs(f.Position[2]-slicePosition(k)[2]) > 1e-9 || f.Orientation == nil || f.PixelSpacing == nil {
			t.Errorf("frame %d geometry %+v", i+1, f)
		}
		if len(f.DimensionIndex) != 2 || f.DimensionIndex[0] != 1 || f.DimensionIndex[1] != i+1 {
			t.Errorf("frame %d dimension index %v", i+1, f.DimensionIndex)
		}
	}
	if len(s.Findings) != 0 {
		t.Errorf("findings on a file this package wrote: %v", s.Findings)
	}
	masks := masksBySource(t, back, sources, 1)
	for k, src := range sources {
		want := make([]byte, mrRows*mrCols)
		if k >= 4 && k <= 6 {
			want = lMask(k)
		}
		if !bytes.Equal(masks[sopUID(src)], want) {
			t.Errorf("slice %d: the mask read back is not the mark", k)
		}
	}
	if err := s.MapToSources(sources, seg.Tolerance{}); err != nil {
		t.Fatal(err)
	}
	for i, f := range s.Frames {
		if f.MappedBy != seg.MappedByBoth || len(f.GeometrySources) != 1 {
			t.Errorf("frame %d mapped by %s with %v", i+1, f.MappedBy, f.GeometrySources)
		}
	}
	// What is written is conformant, by this package's own tables.
	report, err := validate.Dataset(back)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range report.Findings {
		if f.Severity == validate.Error {
			t.Errorf("validate: %s %s: %s", f.Tag, f.Name, f.Message)
		}
	}
}

// TestFramesAreWrittenInSpatialOrderWhateverTheOrderGiven: the same marks on
// the same series, with the files given in ten seeded random orders and in
// reverse, make segmentations whose masks, read by source SOP Instance UID,
// are identical.
func TestFramesAreWrittenInSpatialOrderWhateverTheOrderGiven(t *testing.T) {
	sources := mrSeries(t)
	ds, err := seg.New(sources, lPlanes(sources), baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	want := masksBySource(t, ds, sources, 1)
	orders := [][]int{}
	rng := rand.New(rand.NewSource(20261207))
	for n := 0; n < 10; n++ {
		orders = append(orders, rng.Perm(mrSlices))
	}
	reversed := make([]int, mrSlices)
	for i := range reversed {
		reversed[i] = mrSlices - 1 - i
	}
	orders = append(orders, reversed)
	for _, order := range orders {
		shuffled := make([]*dataset.Dataset, len(order))
		for i, k := range order {
			shuffled[i] = sources[k]
		}
		// The planes are named by source, given in the shuffled order too.
		var planes []seg.Plane
		for _, src := range shuffled {
			for _, k := range []int{4, 5, 6} {
				if src == sources[k] {
					planes = append(planes, seg.Plane{Source: src, Mask: lMask(k)})
				}
			}
		}
		got, err := seg.New(shuffled, []seg.SegmentPlanes{{Segment: 1, Planes: planes}}, baseOptions())
		if err != nil {
			t.Fatalf("order %v: %v", order, err)
		}
		masks := masksBySource(t, got, sources, 1)
		for uid, w := range want {
			if !bytes.Equal(masks[uid], w) {
				t.Errorf("order %v: the mask on %s differs", order, uid)
			}
		}
		s, _ := seg.Read(got)
		for i := 1; i < len(s.Frames); i++ {
			if s.Frames[i].Position[2] <= s.Frames[i-1].Position[2] {
				t.Errorf("order %v: frames are not in position order", order)
			}
		}
	}
}

// TestNewRefusesWhatItWouldHaveToGuess: every refusal is a *MappingError with
// the kind that says why, and nothing is written.
func TestNewRefusesWhatItWouldHaveToGuess(t *testing.T) {
	sources := mrSeries(t)
	plane := func(k int) seg.Plane { return seg.Plane{Source: sources[k], Mask: lMask(k)} }
	one := func(planes ...seg.Plane) []seg.SegmentPlanes {
		return []seg.SegmentPlanes{{Segment: 1, Planes: planes}}
	}
	other := mrSeries(t)[0]
	other.Remove(tag.New(0x0008, 0x0018))
	foreign := mrSeries(t)
	foreign[5].Remove(tag.New(0x0020, 0x000D))
	set(t, foreign[5], tag.New(0x0020, 0x000D), "UI", "1.2.3")

	short := plane(4)
	short.Mask = short.Mask[:10]
	wide := plane(4)
	wide.Mask = append([]byte(nil), wide.Mask...)
	wide.Mask[7] = 255
	stranger := plane(4)
	stranger.Source = mrSeries(t)[3] // equal UID to sources[3], a copy
	stranger.Source.Remove(tag.New(0x0008, 0x0018))
	set(t, stranger.Source, tag.New(0x0008, 0x0018), "UI", "9.9.9")
	beyond := plane(4)
	beyond.Frame = 2

	noGeometry := mrSeries(t)
	noGeometry[4].Remove(tag.New(0x0020, 0x0032))

	for name, c := range map[string]struct {
		sources []*dataset.Dataset
		planes  []seg.SegmentPlanes
		edit    func(*seg.WriteOptions)
		kind    seg.MappingErrorKind
	}{
		"plane of the wrong size":      {sources, one(short), nil, seg.MapPlaneSize},
		"mask of 0 and 255":            {sources, one(wide), nil, seg.MapBadValue},
		"two planes for one frame":     {sources, one(plane(4), plane(4)), nil, seg.MapDuplicate},
		"a source that was not given":  {sources, one(stranger), nil, seg.MapUnknownSource},
		"a frame the source lacks":     {sources, one(beyond), nil, seg.MapUnknownSource},
		"a plane with no source":       {sources, one(seg.Plane{Mask: lMask(4)}), nil, seg.MapUnknownSource},
		"no source at all":             {nil, one(plane(4)), nil, seg.MapUnknownSource},
		"sources of two studies":       {foreign, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{{Source: foreign[4], Mask: lMask(4)}}}}, nil, seg.MapMixedSources},
		"a source with no position":    {noGeometry, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{{Source: noGeometry[4], Mask: lMask(4)}}}}, nil, seg.MapMissingGeometry},
		"no plane":                     {sources, one(), nil, seg.MapNoPlanes},
		"only empty planes":            {sources, one(seg.Plane{Source: sources[4], Mask: make([]byte, mrRows*mrCols)}), nil, seg.MapNoPlanes},
		"a segment that is not there":  {sources, []seg.SegmentPlanes{{Segment: 2, Planes: []seg.Plane{plane(4)}}}, nil, seg.MapBadSegment},
		"no segment description":       {sources, one(plane(4)), func(o *seg.WriteOptions) { o.Segments = nil }, seg.MapBadSegment},
		"a segment with no type code":  {sources, one(plane(4)), func(o *seg.WriteOptions) { o.Segments[0].PropertyType.Value = "" }, seg.MapBadSegment},
		"an automatic segment unnamed": {sources, one(plane(4)), func(o *seg.WriteOptions) { o.Segments[0].Algorithm = seg.Automatic }, seg.MapBadSegment},
		"a type that is not known":     {sources, one(plane(4)), func(o *seg.WriteOptions) { o.Type = seg.Type(9) }, seg.MapUnsupported},
		"fractional without its type":  {sources, one(plane(4)), func(o *seg.WriteOptions) { o.Type = seg.Fractional }, seg.MapBadValue},
		"no content label":             {sources, one(plane(4)), func(o *seg.WriteOptions) { o.ContentLabel = "lower case" }, seg.MapBadValue},
		"no series number":             {sources, one(plane(4)), func(o *seg.WriteOptions) { o.Series.Number = 0 }, seg.MapBadValue},
	} {
		opts := baseOptions()
		opts.Segments = []seg.Segment{lesion()}
		if c.edit != nil {
			c.edit(&opts)
		}
		ds, err := seg.New(c.sources, c.planes, opts)
		var refusal *seg.MappingError
		if !errors.As(err, &refusal) || refusal.Kind != c.kind || ds != nil {
			t.Errorf("%s: got %v, want a MappingError of kind %d", name, err, c.kind)
		}
	}
	// The text of one, as the example shows it.
	_, err := seg.New(sources, one(short), baseOptions())
	if err == nil || !strings.Contains(err.Error(), "the mask has 10 values; source") {
		t.Errorf("error text: %v", err)
	}
}

// TestDeflatedImageFrameCompression: the 1-bit frames in the syntax meant for
// them read back as the same masks.
func TestDeflatedImageFrameCompression(t *testing.T) {
	sources := mrSeries(t)
	opts := baseOptions()
	opts.TransferSyntax = compress.DeflatedImageFrameCompression
	ds, err := seg.New(sources, lPlanes(sources), opts)
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	if back.TransferSyntaxUID() != compress.DeflatedImageFrameCompression {
		t.Fatalf("transfer syntax %s", back.TransferSyntaxUID())
	}
	masks := masksBySource(t, back, sources, 1)
	for _, k := range []int{4, 5, 6} {
		if !bytes.Equal(masks[sopUID(sources[k])], lMask(k)) {
			t.Errorf("slice %d differs after deflating", k)
		}
	}
}

// TestSegmentsOverlapIsComputed: two segments with a pixel in common on one
// slice are YES, and with none NO, whatever the caller thought.
func TestSegmentsOverlapIsComputed(t *testing.T) {
	sources := mrSeries(t)
	second := lesion()
	second.Number, second.Label = 2, "Edema"
	opts := baseOptions()
	opts.Segments = []seg.Segment{lesion(), second}
	apart := make([]byte, mrRows*mrCols)
	apart[0] = 1 // the corner, which the L does not reach
	for want, edge := range map[string][]byte{"NO": apart, "YES": lMask(5)} {
		planes := []seg.SegmentPlanes{
			{Segment: 1, Planes: []seg.Plane{{Source: sources[5], Mask: lMask(5)}}},
			{Segment: 2, Planes: []seg.Plane{{Source: sources[5], Mask: edge}}},
		}
		ds, err := seg.New(sources, planes, opts)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := seg.Read(ds)
		if s.SegmentsOverlap != want || len(s.Frames) != 2 || s.Frames[0].Segment != 1 || s.Frames[1].Segment != 2 {
			t.Errorf("want %s: overlap %q, frames %+v", want, s.SegmentsOverlap, s.Frames)
		}
	}
}

// TestKeepEmptyFramesAndPerFrameOrientation: an empty plane is written when
// asked, and sources that differ in orientation give each frame its own.
func TestKeepEmptyFramesAndPerFrameOrientation(t *testing.T) {
	sources := mrSeries(t)
	opts := baseOptions()
	opts.KeepEmptyFrames = true
	empty := seg.Plane{Source: sources[2], Mask: make([]byte, mrRows*mrCols)}
	ds, err := seg.New(sources, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{{Source: sources[4], Mask: lMask(4)}, empty}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := seg.Read(ds); len(s.Frames) != 2 {
		t.Errorf("%d frames with KeepEmptyFrames, want 2", len(s.Frames))
	}

	tilted := mrSeries(t)
	set(t, tilted[5], tag.New(0x0020, 0x0037), "DS", []float64{1, 0, 0, 0, 1, 0})
	ds, err = seg.New(tilted, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{{Source: tilted[4], Mask: lMask(4)}, {Source: tilted[5], Mask: lMask(5)}}}}, baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := seg.Read(ds)
	if s.Frames[0].Orientation == nil || s.Frames[1].Orientation == nil || *s.Frames[0].Orientation == *s.Frames[1].Orientation {
		t.Errorf("per-frame orientations %+v", s.Frames)
	}
}
