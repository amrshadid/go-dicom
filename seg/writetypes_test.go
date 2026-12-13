package seg_test

import (
	"math"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// fraction is a value that depends on the pixel, so that a transposed or shifted
// frame is detectable, and that is not a multiple of any maximum.
func fractions(slice int) []float64 {
	out := make([]float64, mrRows*mrCols)
	for r := 10; r < 30; r++ {
		for c := 20 + slice; c < 50; c++ {
			out[r*mrCols+c] = math.Mod(float64(r*7+c*13+slice*3), 97) / 96
		}
	}
	return out
}

func fractionalOptions(typ seg.FractionalType, max int) seg.WriteOptions {
	o := baseOptions()
	o.Type = seg.Fractional
	o.FractionalType = typ
	o.MaxFractional = max
	return o
}

func fractionalPlanes(sources []*dataset.Dataset) []seg.SegmentPlanes {
	var planes []seg.Plane
	for _, k := range []int{3, 4, 5} {
		planes = append(planes, seg.Plane{Source: sources[k], Fractions: fractions(k)})
	}
	return []seg.SegmentPlanes{{Segment: 1, Planes: planes}}
}

// TestFractionalStoresRoundOfValueTimesMax: for both fractional types and for
// the maximum 255, 100 and 1, the stored value of every pixel is
// round(fraction * max), the attributes say so, and they come back by source.
func TestFractionalStoresRoundOfValueTimesMax(t *testing.T) {
	for _, c := range []struct {
		typ seg.FractionalType
		max int
		set int
	}{{seg.Probability, 0, 255}, {seg.Occupancy, 100, 100}, {seg.Probability, 1, 1}} {
		sources := mrSeries(t)
		ds, err := seg.New(sources, fractionalPlanes(sources), fractionalOptions(c.typ, c.max))
		if err != nil {
			t.Fatal(err)
		}
		back := readBack(t, ds)
		s, err := seg.Read(back)
		if err != nil {
			t.Fatal(err)
		}
		if s.Type != seg.Fractional || s.Fractional != c.typ || s.MaxFractional != c.set || s.BitsAllocated != 8 || len(s.Findings) != 0 {
			t.Errorf("max %d: read %+v", c.max, s)
			continue
		}
		p, err := s.Pixels(back)
		if err != nil {
			t.Fatal(err)
		}
		for i, k := range []int{3, 4, 5} {
			frame, err := p.Frame(i)
			if err != nil {
				t.Fatal(err)
			}
			for px, v := range fractions(k) {
				if want := byte(math.Round(v * float64(c.set))); frame[px] != want {
					t.Fatalf("max %d slice %d pixel %d: stored %d, want %d", c.set, k, px, frame[px], want)
				}
			}
			mask, found, err := p.Mask(1, seg.SourceFrame{SOPInstanceUID: sopUID(sources[k])})
			if err != nil || !found || len(mask) != mrRows*mrCols {
				t.Errorf("slice %d by source: %v %v", k, found, err)
			}
		}
	}
}

// TestFractionalRefusesWhatIsNotAFraction: a value outside 0 to 1, NaN, a Mask
// where Fractions go, and Fractions where a Mask goes.
func TestFractionalRefusesWhatIsNotAFraction(t *testing.T) {
	sources := mrSeries(t)
	for name, plane := range map[string]seg.Plane{
		"above one":  {Source: sources[4], Fractions: withValue(1.5)},
		"negative":   {Source: sources[4], Fractions: withValue(-0.1)},
		"NaN":        {Source: sources[4], Fractions: withValue(math.NaN())},
		"a mask":     {Source: sources[4], Mask: lMask(4)},
		"too short":  {Source: sources[4], Fractions: make([]float64, 5)},
		"both kinds": {Source: sources[4], Fractions: fractions(4), Mask: lMask(4)},
	} {
		_, err := seg.New(sources, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{plane}}}, fractionalOptions(seg.Probability, 255))
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	_, err := seg.New(sources, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{{Source: sources[4], Fractions: fractions(4)}}}}, baseOptions())
	if err == nil {
		t.Error("fractions in a BINARY object were accepted")
	}
	o := fractionalOptions(seg.Probability, 300)
	if _, err := seg.New(sources, fractionalPlanes(sources), o); err == nil {
		t.Error("a maximum above 255 was accepted")
	}
}

func withValue(v float64) []float64 {
	out := make([]float64, mrRows*mrCols)
	out[100] = v
	return out
}

func labelOptions() seg.WriteOptions {
	o := baseOptions()
	o.Type = seg.LabelMap
	o.Segments = []seg.Segment{lesion(), second()}
	return o
}

func second() seg.Segment {
	s := lesion()
	s.Number, s.Label = 2, "Edema"
	s.PropertyType = codes.Code{Value: "79654002", SchemeDesignator: "SCT", Meaning: "Edema"}
	return s
}

// labelPlanes: segment 1 is the L on slices 4 to 6; segment 2 a block on 5 to 7
// that touches nothing of the L.
func labelPlanes(sources []*dataset.Dataset) []seg.SegmentPlanes {
	var one, two []seg.Plane
	for _, k := range []int{4, 5, 6} {
		one = append(one, seg.Plane{Source: sources[k], Mask: lMask(k)})
	}
	for _, k := range []int{7, 5, 6} {
		m := make([]byte, mrRows*mrCols)
		for r := 34; r < 44; r++ {
			for c := 40; c < 50+k; c++ {
				m[r*mrCols+c] = 1
			}
		}
		two = append(two, seg.Plane{Source: sources[k], Mask: m})
	}
	return []seg.SegmentPlanes{{Segment: 1, Planes: one}, {Segment: 2, Planes: two}}
}

// TestLabelMapHoldsEverySegmentInOneFrame: two segments on overlapping stacks
// make one frame for each slice either lies on (four, not six), whose pixels
// are the segment numbers; the SOP class, Segments Overlap and the dimension say
// it is a label map.
func TestLabelMapHoldsEverySegmentInOneFrame(t *testing.T) {
	sources := mrSeries(t)
	ds, err := seg.New(sources, labelPlanes(sources), labelOptions())
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != seg.LabelMap || s.SOPClassUID != seg.LabelMapSegmentationStorage || s.SegmentsOverlap != "NO" || s.BitsAllocated != 8 || len(s.Findings) != 0 {
		t.Fatalf("read %+v", s)
	}
	if len(s.Frames) != 4 {
		t.Fatalf("%d frames, want 4 (slices 4 to 7)", len(s.Frames))
	}
	p, err := s.Pixels(back)
	if err != nil {
		t.Fatal(err)
	}
	for i, k := range []int{4, 5, 6, 7} {
		f := s.Frames[i]
		if len(f.Sources) != 1 || f.Sources[0].SOPInstanceUID != sopUID(sources[k]) || len(f.DimensionIndex) != 1 || f.DimensionIndex[0] != i+1 {
			t.Errorf("frame %d: %+v", i, f)
		}
		labels, err := p.Labels(i)
		if err != nil {
			t.Fatal(err)
		}
		for px, v := range labels {
			var want uint16
			if k <= 6 && lMask(k)[px] == 1 {
				want = 1
			}
			r, c := px/mrCols, px%mrCols
			if k >= 5 && r >= 34 && r < 44 && c >= 40 && c < 50+k {
				want = 2
			}
			if v != want {
				t.Fatalf("slice %d pixel %d: label %d, want %d", k, px, v, want)
			}
		}
	}
	for number, slices := range map[int][]int{1: {4, 5, 6}, 2: {5, 6, 7}} {
		for _, k := range slices {
			mask, found, err := p.Mask(number, seg.SourceFrame{SOPInstanceUID: sopUID(sources[k])})
			if err != nil || !found {
				t.Fatalf("segment %d slice %d: %v %v", number, k, found, err)
			}
			n := 0
			for _, v := range mask {
				n += int(v)
			}
			if n == 0 {
				t.Errorf("segment %d has nothing on slice %d", number, k)
			}
		}
	}
}

// TestLabelMapOf300SegmentsIs16Bit: a segment number above 255 makes the pixels
// 16 bits, and label 300 comes back.
func TestLabelMapOf300SegmentsIs16Bit(t *testing.T) {
	sources := mrSeries(t)
	o := labelOptions()
	o.Segments = nil
	for n := 1; n <= 300; n++ {
		s := lesion()
		s.Number, s.Label = n, "S"+strings.Repeat("x", n%5)
		o.Segments = append(o.Segments, s)
	}
	planes := labelPlanes(sources)
	planes[1].Segment = 300
	ds, err := seg.New(sources, planes, o)
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	if s.BitsAllocated != 16 || len(s.Findings) != 0 {
		t.Fatalf("read %+v", s)
	}
	p, err := s.Pixels(back)
	if err != nil {
		t.Fatal(err)
	}
	labels, _ := p.Labels(1)
	seen := map[uint16]bool{}
	for _, v := range labels {
		seen[v] = true
	}
	if !seen[1] || !seen[300] || len(seen) != 3 {
		t.Errorf("labels on slice 5: %v", seen)
	}
}

// TestLabelMapRefusesOverlapNamingThePixel: two segments with a pixel set at one
// pixel cannot be one label; the error says which pixel and which segments.
func TestLabelMapRefusesOverlapNamingThePixel(t *testing.T) {
	sources := mrSeries(t)
	planes := labelPlanes(sources)
	// Segment 2 on slice 5 takes the pixel at row 12, column 21, the bar of the L.
	bad := make([]byte, mrRows*mrCols)
	bad[12*mrCols+21] = 1
	planes[1].Planes = []seg.Plane{{Source: sources[5], Mask: bad}}
	_, err := seg.New(sources, planes, labelOptions())
	me, ok := err.(*seg.MappingError)
	if !ok || me.Kind != seg.MapBadValue {
		t.Fatalf("got %v", err)
	}
	for _, want := range []string{"row 12, column 21", "segments 1 and 2"} {
		if !strings.Contains(me.Error(), want) {
			t.Errorf("%q is not in %q", want, me.Error())
		}
	}
	// The same planes are fine in a BINARY object, which says they overlap.
	o := labelOptions()
	o.Type = seg.Binary
	ds, err := seg.New(sources, planes, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(tag.New(0x0062, 0x0013)); got != "YES" {
		t.Errorf("Segments Overlap %q", got)
	}
}

// TestPlanesGivenByGeometryLieWhereTheyAreSaid: planes with no source image are
// placed by their geometry alone, come back in position order with the geometry
// given, and the object references no image.
func TestPlanesGivenByGeometryLieWhereTheyAreSaid(t *testing.T) {
	sources := mrSeries(t)
	var planes []seg.Plane
	for _, k := range []int{6, 4, 5} {
		g, err := volume.PlaneOf(sources[k], 0)
		if err != nil {
			t.Fatal(err)
		}
		planes = append(planes, seg.Plane{Geometry: &g, Mask: lMask(k)})
	}
	ds, err := seg.New(sources[:1], []seg.SegmentPlanes{{Segment: 1, Planes: planes}}, baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Frames) != 3 || len(s.ReferencedSeries) != 0 || s.FrameOfReferenceUID == "" {
		t.Fatalf("frames %d, references %d, FoR %q", len(s.Frames), len(s.ReferencedSeries), s.FrameOfReferenceUID)
	}
	p, _ := s.Pixels(back)
	for i, k := range []int{4, 5, 6} {
		f := s.Frames[i]
		if len(f.Sources) != 0 || f.MappedBy != seg.MappedNone {
			t.Errorf("frame %d names a source: %+v", i, f)
		}
		if f.Position == nil || math.Abs(f.Position[2]-slicePosition(k)[2]) > 1e-9 {
			t.Errorf("frame %d position %v", i, f.Position)
		}
		frame, _ := p.Frame(i)
		want := lMask(k)
		for px := range want {
			if frame[px] != want[px] {
				t.Fatalf("frame %d is not the mask of slice %d", i, k)
			}
		}
	}
	// By geometry the frames find the slices they lie on.
	if err := s.MapToSources(sources, seg.Tolerance{}); err != nil {
		t.Fatal(err)
	}
	for i, k := range []int{4, 5, 6} {
		f := s.Frames[i]
		if f.MappedBy != seg.MappedByGeometry || len(f.GeometrySources) != 1 || f.GeometrySources[0].SOPInstanceUID != sopUID(sources[k]) {
			t.Errorf("frame %d: %s %v", i, f.MappedBy, f.GeometrySources)
		}
	}
}

// TestGeometryPlanesRefuseWhatIsAmbiguous: a plane with a source and a geometry,
// planes of both kinds, two planes at one place, a size that is not the mask's,
// and a geometry that is not one.
func TestGeometryPlanesRefuseWhatIsAmbiguous(t *testing.T) {
	sources := mrSeries(t)
	g, _ := volume.PlaneOf(sources[4], 0)
	h, _ := volume.PlaneOf(sources[5], 0)
	wide := h
	wide.PixelSpacing[0] *= 1.5
	flat := g
	flat.PixelSpacing = [2]float64{0, 1}
	short := g
	short.Rows = 5
	thin := g
	thin.SliceThickness = 0
	for name, planes := range map[string][]seg.Plane{
		"both":      {{Source: sources[4], Geometry: &g, Mask: lMask(4)}},
		"mixed":     {{Geometry: &g, Mask: lMask(4)}, {Source: sources[5], Mask: lMask(5)}},
		"same spot": {{Geometry: &g, Mask: lMask(4)}, {Geometry: &g, Mask: lMask(4)}},
		"the size":  {{Geometry: &short, Mask: lMask(4)}},
		"spacing":   {{Geometry: &flat, Mask: lMask(4)}},
		"thickness": {{Geometry: &thin, Mask: lMask(4)}},
		"none":      {{Mask: lMask(4)}},
		"unequal":   {{Geometry: &g, Mask: lMask(4)}, {Geometry: &wide, Mask: lMask(5)}},
	} {
		if _, err := seg.New(sources, []seg.SegmentPlanes{{Segment: 1, Planes: planes}}, baseOptions()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// enhanced builds one enhanced MR image of the series: its slices as frames, with
// the geometry in the functional groups and nowhere else.
func enhanced(t fataler, slices []*dataset.Dataset) *dataset.Dataset {
	ds := dataset.NewDataset()
	first := slices[0]
	for _, tg := range []tag.Tag{
		tag.New(0x0010, 0x0010), tag.New(0x0010, 0x0020), tag.New(0x0010, 0x0030), tag.New(0x0010, 0x0040),
		tag.New(0x0020, 0x000D), tag.New(0x0020, 0x000E), tag.New(0x0020, 0x0052), tag.New(0x0008, 0x0020),
		tag.New(0x0008, 0x0030), tag.New(0x0008, 0x0050), tag.New(0x0020, 0x0010), tag.New(0x0008, 0x0060),
		tag.New(0x0020, 0x0011), tag.New(0x0008, 0x0070), tag.New(0x0028, 0x0002), tag.New(0x0028, 0x0004),
		tag.New(0x0028, 0x0010), tag.New(0x0028, 0x0011), tag.New(0x0028, 0x0100), tag.New(0x0028, 0x0101),
		tag.New(0x0028, 0x0102), tag.New(0x0028, 0x0103),
	} {
		if e, ok := first.Get(tg); ok {
			if err := ds.Add(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	set(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.4.1")
	set(t, ds, tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.8.498.77")
	set(t, ds, tag.New(0x0020, 0x0013), dataelem.IS, 1)
	set(t, ds, tag.New(0x0028, 0x0008), dataelem.IS, len(slices))
	var pixels []byte
	var perFrame []*dataset.Dataset
	for _, s := range slices {
		pos, _ := s.Get(tag.New(0x0020, 0x0032))
		position := dataset.NewDataset()
		if err := position.Add(pos); err != nil {
			t.Fatal(err)
		}
		item := dataset.NewDataset()
		if err := item.Add(sequenceHolder(tag.New(0x0020, 0x9113), position)); err != nil {
			t.Fatal(err)
		}
		perFrame = append(perFrame, item)
		px, _ := s.Get(tag.New(0x7FE0, 0x0010))
		b, _ := px.GetValue().([]byte)
		pixels = append(pixels, b...)
	}
	measures, orient := dataset.NewDataset(), dataset.NewDataset()
	sp, _ := first.Get(tag.New(0x0028, 0x0030))
	th, _ := first.Get(tag.New(0x0018, 0x0050))
	io, _ := first.Get(tag.New(0x0020, 0x0037))
	for _, e := range []*dataelem.DataElement{sp, th} {
		if err := measures.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := orient.Add(io); err != nil {
		t.Fatal(err)
	}
	shared := dataset.NewDataset()
	if err := shared.Add(sequenceHolder(tag.New(0x0028, 0x9110), measures)); err != nil {
		t.Fatal(err)
	}
	if err := shared.Add(sequenceHolder(tag.New(0x0020, 0x9116), orient)); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetSequence(tag.New(0x5200, 0x9229), shared); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetSequence(tag.New(0x5200, 0x9230), perFrame...); err != nil {
		t.Fatal(err)
	}
	set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, pixels)
	return ds
}

func sequenceHolder(t tag.Tag, item *dataset.Dataset) *dataelem.DataElement {
	h := dataset.NewDataset()
	_ = h.SetSequence(t, item)
	e, _ := h.Get(t)
	return e
}

// TestEnhancedSourceIsReferencedByFrame: a mark on frames 5, 6 and 7 of a
// multi-frame image refers to the image and to the frame each plane lies on; a
// plane with no frame is refused for such an image.
func TestEnhancedSourceIsReferencedByFrame(t *testing.T) {
	slices := mrSeries(t)
	img := enhanced(t, slices)
	var planes []seg.Plane
	for _, k := range []int{6, 4, 5} {
		planes = append(planes, seg.Plane{Source: img, Frame: k + 1, Mask: lMask(k)})
	}
	ds, err := seg.New([]*dataset.Dataset{img}, []seg.SegmentPlanes{{Segment: 1, Planes: planes}}, baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Findings) != 0 || len(s.Frames) != 3 {
		t.Fatalf("frames %d, findings %v", len(s.Frames), s.Findings)
	}
	p, _ := s.Pixels(back)
	for i, k := range []int{4, 5, 6} {
		f := s.Frames[i]
		if len(f.Sources) != 1 || f.Sources[0].SOPInstanceUID != sopUID(img) || f.Sources[0].Frame != k+1 {
			t.Errorf("frame %d: %+v, want frame %d of the image", i, f.Sources, k+1)
		}
		mask, found, err := p.Mask(1, seg.SourceFrame{SOPInstanceUID: sopUID(img), Frame: k + 1})
		if err != nil || !found {
			t.Fatalf("frame %d: %v %v", k+1, found, err)
		}
		want := lMask(k)
		for px := range want {
			if mask[px] != want[px] {
				t.Fatalf("frame %d: mask differs at %d", k+1, px)
			}
		}
	}
	if _, err := seg.New([]*dataset.Dataset{img}, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{{Source: img, Mask: lMask(4)}}}}, baseOptions()); err == nil {
		t.Error("a plane with no frame was accepted for a multi-frame image")
	}
	if _, err := seg.New([]*dataset.Dataset{img}, []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{{Source: img, Frame: 13, Mask: lMask(4)}}}}, baseOptions()); err == nil {
		t.Error("a frame the image does not have was accepted")
	}
}

// TestLabelMapDescribesEveryValueItHolds: a label map's pixels outside every
// segment hold 0, so segment 0 is described in the Segment Sequence as the
// background (PS3.3 C.8.20.2.3.3: every value held is described), and Pixel
// Padding Value 0 names it (C.8.20.2.4).
func TestLabelMapDescribesEveryValueItHolds(t *testing.T) {
	sources := mrSeries(t)
	ds, err := seg.New(sources, labelPlanes(sources), labelOptions())
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := back.Uint(tag.New(0x0028, 0x0120)); !ok || v != 0 {
		t.Errorf("Pixel Padding Value %d %v, want 0", v, ok)
	}
	bg, ok := s.Segment(0)
	if !ok {
		t.Fatalf("segment 0, the background, is not described: %+v", s.Segments)
	}
	background := codes.Code{Value: "125040", SchemeDesignator: "DCM", Meaning: "Background"}
	if bg.Label != "Background" || bg.Category != background || bg.PropertyType != background {
		t.Errorf("segment 0 is %+v", bg)
	}
	p, err := s.Pixels(back)
	if err != nil {
		t.Fatal(err)
	}
	for i := range s.Frames {
		labels, err := p.Labels(i)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range labels {
			if _, ok := s.Segment(int(v)); !ok {
				t.Fatalf("frame %d holds %d, which no segment describes", i, v)
			}
		}
	}
}
