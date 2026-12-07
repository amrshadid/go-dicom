package sr_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
)

func rawFloats(v ...float32) []byte {
	var b []byte
	for _, f := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(f))
	}
	return b
}

func rawUS(v ...uint16) []byte {
	var b []byte
	for _, n := range v {
		b = binary.LittleEndian.AppendUint16(b, n)
	}
	return b
}

func put(t *testing.T, ds *dataset.Dataset, at tag.Tag, vr dataelem.VR, value any) {
	t.Helper()
	if err := ds.Add(dataelem.NewDataElement(at, vr, value)); err != nil {
		t.Fatal(err)
	}
}

func putSeq(t *testing.T, ds *dataset.Dataset, at tag.Tag, items ...*dataset.Dataset) {
	t.Helper()
	s := sequence.New()
	for _, i := range items {
		if err := s.Append(i); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.AddSequence(at, s); err != nil {
		t.Fatal(err)
	}
}

func padded(s string) []byte {
	if len(s)%2 == 1 {
		s += " "
	}
	return []byte(s)
}

// itemDS is a content item as a file holds it, with a concept name.
func itemDS(t *testing.T, rel, valueType string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	if rel != "" {
		put(t, ds, tag.New(0x0040, 0xA010), dataelem.CS, padded(rel))
	}
	put(t, ds, tag.New(0x0040, 0xA040), dataelem.CS, padded(valueType))
	c := dataset.NewDataset()
	put(t, c, tag.New(0x0008, 0x0100), dataelem.SH, padded("C1"))
	put(t, c, tag.New(0x0008, 0x0102), dataelem.SH, padded("99TEST"))
	put(t, c, tag.New(0x0008, 0x0104), dataelem.LO, padded(valueType))
	putSeq(t, ds, tag.New(0x0040, 0xA043), c)
	return ds
}

// coordsReport is a report whose items are one of each kind of coordinates
// and reference.
func coordsReport(t *testing.T) *dataset.Dataset {
	t.Helper()
	root := itemDS(t, "", "CONTAINER")
	put(t, root, tag.New(0x0040, 0xA050), dataelem.CS, padded("SEPARATE"))
	var kids []*dataset.Dataset

	sc := itemDS(t, "INFERRED FROM", "SCOORD")
	put(t, sc, tag.New(0x0070, 0x0023), dataelem.CS, padded("POLYLINE"))
	put(t, sc, tag.New(0x0070, 0x0022), dataelem.FL, rawFloats(1.5, 2.5, 3, 4, 5.25, 6))
	put(t, sc, tag.New(0x0048, 0x0301), dataelem.CS, padded("VOLUME"))
	put(t, sc, tag.New(0x0070, 0x031A), dataelem.UI, padded("1.2.3.99"))
	kids = append(kids, sc)

	s3 := itemDS(t, "INFERRED FROM", "SCOORD3D")
	put(t, s3, tag.New(0x0070, 0x0023), dataelem.CS, padded("POLYGON"))
	put(t, s3, tag.New(0x0070, 0x0022), dataelem.FL, rawFloats(0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 0, 0))
	put(t, s3, tag.New(0x3006, 0x0024), dataelem.UI, padded("1.2.3.4.5.6"))
	kids = append(kids, s3)

	tc := itemDS(t, "INFERRED FROM", "TCOORD")
	put(t, tc, tag.New(0x0040, 0xA130), dataelem.CS, padded("SEGMENT"))
	put(t, tc, tag.New(0x0040, 0xA138), dataelem.DS, padded("0.5\\2.0"))
	kids = append(kids, tc)

	img := itemDS(t, "SELECTED FROM", "IMAGE")
	ref := dataset.NewDataset()
	put(t, ref, tag.New(0x0008, 0x1150), dataelem.UI, padded("1.2.840.10008.5.1.4.1.1.4.1"))
	put(t, ref, tag.New(0x0008, 0x1155), dataelem.UI, padded("1.2.3.9.1"))
	put(t, ref, tag.New(0x0008, 0x1160), dataelem.IS, padded("2\\7"))
	put(t, ref, tag.New(0x0062, 0x000B), dataelem.US, rawUS(3, 4))
	ps := dataset.NewDataset()
	put(t, ps, tag.New(0x0008, 0x1150), dataelem.UI, padded("1.2.840.10008.5.1.4.1.1.11.1"))
	put(t, ps, tag.New(0x0008, 0x1155), dataelem.UI, padded("1.2.3.9.2"))
	putSeq(t, ref, tag.New(0x0008, 0x1199), ps)
	rw := dataset.NewDataset()
	put(t, rw, tag.New(0x0008, 0x1150), dataelem.UI, padded("1.2.840.10008.5.1.4.1.1.67"))
	put(t, rw, tag.New(0x0008, 0x1155), dataelem.UI, padded("1.2.3.9.3"))
	putSeq(t, ref, tag.New(0x0008, 0x114B), rw)
	putSeq(t, img, tag.New(0x0008, 0x1199), ref)
	kids = append(kids, img)

	wave := itemDS(t, "CONTAINS", "WAVEFORM")
	wref := dataset.NewDataset()
	put(t, wref, tag.New(0x0008, 0x1150), dataelem.UI, padded("1.2.840.10008.5.1.4.1.1.9.1.1"))
	put(t, wref, tag.New(0x0008, 0x1155), dataelem.UI, padded("1.2.3.10"))
	put(t, wref, tag.New(0x0040, 0xA0B0), dataelem.US, rawUS(1, 2, 3, 4))
	putSeq(t, wave, tag.New(0x0008, 0x1199), wref)
	kids = append(kids, wave)

	putSeq(t, root, tag.New(0x0040, 0xA730), kids...)
	return root
}

// TestTypedCoordinatesAndReferencesAreRead: the shapes, the time range, and the
// frames, segments, presentation state, value mappings and channels of the
// references come out typed, float32-exact, and without issues.
func TestTypedCoordinatesAndReferencesAreRead(t *testing.T) {
	tree, err := sr.ReadContentTree(coordsReport(t))
	if err != nil {
		t.Fatal(err)
	}
	sc, s3, tc, img, wave := tree.Children[0], tree.Children[1], tree.Children[2], tree.Children[3], tree.Children[4]
	if want := (&sr.SpatialCoords{GraphicType: "POLYLINE", Points: [][2]float32{{1.5, 2.5}, {3, 4}, {5.25, 6}},
		PixelOriginInterpretation: "VOLUME", FiducialUID: "1.2.3.99"}); !reflect.DeepEqual(sc.SCoord, want) {
		t.Errorf("SCOORD %+v, want %+v", sc.SCoord, want)
	}
	if want := (&sr.SpatialCoords3D{GraphicType: "POLYGON", Points: [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 0, 0}},
		FrameOfReferenceUID: "1.2.3.4.5.6"}); !reflect.DeepEqual(s3.SCoord3D, want) {
		t.Errorf("SCOORD3D %+v, want %+v", s3.SCoord3D, want)
	}
	if want := (&sr.TemporalCoords{RangeType: "SEGMENT", TimeOffsets: []string{"0.5", "2.0"}}); !reflect.DeepEqual(tc.TCoord, want) {
		t.Errorf("TCOORD %+v, want %+v", tc.TCoord, want)
	}
	if want := (&sr.ReferenceDetails{Frames: []int{2, 7}, Segments: []int{3, 4},
		PresentationState:      &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.11.1", SOPInstanceUID: "1.2.3.9.2"},
		RealWorldValueMappings: []sr.Reference{{SOPClassUID: "1.2.840.10008.5.1.4.1.1.67", SOPInstanceUID: "1.2.3.9.3"}}}); !reflect.DeepEqual(img.ReferenceDetails, want) {
		t.Errorf("IMAGE %+v, want %+v", img.ReferenceDetails, want)
	}
	if want := (&sr.ReferenceDetails{Channels: [][2]int{{1, 2}, {3, 4}}}); !reflect.DeepEqual(wave.ReferenceDetails, want) {
		t.Errorf("WAVEFORM %+v, want %+v", wave.ReferenceDetails, want)
	}
	tree.Walk(func(c *sr.ContentItem) bool {
		if len(c.Issues) > 0 {
			t.Errorf("%s: issues %v", c.ValueType, c.Issues)
		}
		return true
	})
	if sc.Reference != nil || img.Reference == nil || img.Reference.SOPInstanceUID != "1.2.3.9.1" {
		t.Errorf("the reference of an image is its instance: %+v", img.Reference)
	}
}

// TestUnchangedTypedItemsAreWrittenAsTheyWereRead: reading a report and writing
// its tree back gives the same elements, byte for byte, with the typed fields
// there to be changed; an item with nil typed fields and a Dataset is written as
// its Dataset has it.
func TestUnchangedTypedItemsAreWrittenAsTheyWereRead(t *testing.T) {
	source := coordsReport(t)
	tree, err := sr.ReadContentTree(source)
	if err != nil {
		t.Fatal(err)
	}
	want := contentOf(source)
	for name, mutate := range map[string]func(){
		"as read": func() {},
		"fields nil, Dataset kept": func() {
			tree.Walk(func(c *sr.ContentItem) bool {
				c.SCoord, c.SCoord3D, c.TCoord, c.ReferenceDetails = nil, nil, nil, nil
				return true
			})
		},
	} {
		tree, err = sr.ReadContentTree(source)
		if err != nil {
			t.Fatal(err)
		}
		mutate()
		out := dataset.NewDataset()
		if err := sr.WriteContentTree(out, tree); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := contentOf(out); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: written content differs from what was read:\n got %v\nwant %v", name, got, want)
		}
	}
}

// TestChangedTypedValuesAreWrittenFromTheFields: a changed shape, range and
// reference are written as the new value, in the standard's attributes.
func TestChangedTypedValuesAreWrittenFromTheFields(t *testing.T) {
	tree, err := sr.ReadContentTree(coordsReport(t))
	if err != nil {
		t.Fatal(err)
	}
	tree.Children[0].SCoord.Points = [][2]float32{{10, 20}, {30, 40}}
	tree.Children[0].SCoord.PixelOriginInterpretation = "FRAME"
	tree.Children[1].SCoord3D.Points[2] = [3]float32{9, 9, 9}
	tree.Children[1].SCoord3D.Points[3] = tree.Children[1].SCoord3D.Points[0]
	tree.Children[2].TCoord = &sr.TemporalCoords{RangeType: "POINT", SamplePositions: []uint32{5}}
	tree.Children[3].ReferenceDetails.Frames = []int{9}
	tree.Children[3].ReferenceDetails.PresentationState = nil
	out := dataset.NewDataset()
	if err := sr.WriteContentTree(out, tree); err != nil {
		t.Fatal(err)
	}
	back, err := sr.ReadContentTree(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Children[0].SCoord; got.GraphicType != "POLYLINE" || !reflect.DeepEqual(got.Points, [][2]float32{{10, 20}, {30, 40}}) || got.PixelOriginInterpretation != "FRAME" {
		t.Errorf("SCOORD %+v", got)
	}
	if got := back.Children[1].SCoord3D.Points[2]; got != [3]float32{9, 9, 9} {
		t.Errorf("SCOORD3D point %v", got)
	}
	if got := back.Children[2].TCoord; got.RangeType != "POINT" || !reflect.DeepEqual(got.SamplePositions, []uint32{5}) || len(got.TimeOffsets) != 0 {
		t.Errorf("TCOORD %+v (the old offsets must not stay beside the new sample positions)", got)
	}
	if got := back.Children[3].ReferenceDetails; !reflect.DeepEqual(got.Frames, []int{9}) || got.PresentationState != nil || len(got.RealWorldValueMappings) != 1 {
		t.Errorf("IMAGE details %+v", got)
	}
	for _, c := range back.Children {
		if len(c.Issues) > 0 {
			t.Errorf("%s: %v", c.ValueType, c.Issues)
		}
	}
}

// TestTypedItemsBuiltFromNothing: every graphic type, in 2D and 3D, and every
// range type are written and read back, and what the standard forbids is refused.
func TestTypedItemsBuiltFromNothing(t *testing.T) {
	name := &codes.Code{Value: "C1", SchemeDesignator: "99TEST", Meaning: "m"}
	write := func(item *sr.ContentItem) (*sr.ContentItem, error) {
		root := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: name, Children: []*sr.ContentItem{item}}
		item.ConceptName = name
		item.RelationshipType = sr.RelationshipInferredFrom
		out := dataset.NewDataset()
		if err := sr.WriteContentTree(out, root); err != nil {
			return nil, err
		}
		back, err := sr.ReadContentTree(out)
		if err != nil {
			return nil, err
		}
		return back.Children[0], nil
	}
	p2 := func(n int) [][2]float32 {
		out := make([][2]float32, n)
		for i := range out {
			out[i] = [2]float32{float32(i), float32(2 * i)}
		}
		return out
	}
	p3 := func(n int) [][3]float32 {
		out := make([][3]float32, n)
		for i := range out {
			out[i] = [3]float32{float32(i), float32(2 * i), float32(3 * i)}
		}
		return out
	}
	for _, c := range []struct {
		graphic string
		n       int
		ok2D    bool
		ok3D    bool
	}{
		{"POINT", 1, true, true}, {"POINT", 2, false, false}, {"MULTIPOINT", 3, true, true}, {"MULTIPOINT", 0, false, false},
		{"POLYLINE", 2, true, true}, {"POLYLINE", 1, false, false}, {"CIRCLE", 2, true, false}, {"CIRCLE", 3, false, false},
		{"ELLIPSE", 4, true, true}, {"ELLIPSE", 3, false, false}, {"ELLIPSOID", 6, false, true}, {"ELLIPSOID", 4, false, false},
		{"POLYGON", 4, false, false}, {"BLOB", 1, false, false},
	} {
		got, err := write(&sr.ContentItem{ValueType: sr.ValueTypeSCoord, SCoord: &sr.SpatialCoords{GraphicType: c.graphic, Points: p2(c.n)}})
		if (err == nil) != c.ok2D {
			t.Errorf("SCOORD %s with %d points: err %v, want ok=%v", c.graphic, c.n, err, c.ok2D)
		} else if err == nil && (len(got.SCoord.Points) != c.n || len(got.Issues) > 0) {
			t.Errorf("SCOORD %s: %+v %v", c.graphic, got.SCoord, got.Issues)
		}
		got3, err := write(&sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, SCoord3D: &sr.SpatialCoords3D{GraphicType: c.graphic, Points: p3(c.n), FrameOfReferenceUID: "1.2.3"}})
		if (err == nil) != c.ok3D {
			t.Errorf("SCOORD3D %s with %d points: err %v, want ok=%v", c.graphic, c.n, err, c.ok3D)
		} else if err == nil && (len(got3.SCoord3D.Points) != c.n || len(got3.Issues) > 0) {
			t.Errorf("SCOORD3D %s: %+v %v", c.graphic, got3.SCoord3D, got3.Issues)
		}
	}
	// A POLYGON must be closed, and in a frame of reference.
	closed := [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 0, 0}}
	if _, err := write(&sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, SCoord3D: &sr.SpatialCoords3D{GraphicType: "POLYGON", Points: closed, FrameOfReferenceUID: "1.2"}}); err != nil {
		t.Errorf("a closed polygon: %v", err)
	}
	if _, err := write(&sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, SCoord3D: &sr.SpatialCoords3D{GraphicType: "POLYGON", Points: closed}}); err == nil {
		t.Error("an SCOORD3D with no frame of reference was written")
	}
	nan := p2(2)
	nan[1][0] = float32(math.NaN())
	if _, err := write(&sr.ContentItem{ValueType: sr.ValueTypeSCoord, SCoord: &sr.SpatialCoords{GraphicType: "CIRCLE", Points: nan}}); err == nil {
		t.Error("a NaN was written into Graphic Data")
	}

	for _, c := range []struct {
		tc *sr.TemporalCoords
		ok bool
	}{
		{&sr.TemporalCoords{RangeType: "POINT", SamplePositions: []uint32{3}}, true},
		{&sr.TemporalCoords{RangeType: "MULTIPOINT", TimeOffsets: []string{"0.1", "2", "3.5"}}, true},
		{&sr.TemporalCoords{RangeType: "SEGMENT", DateTimes: []string{"20240102030405", "20240102030406"}}, true},
		{&sr.TemporalCoords{RangeType: "MULTISEGMENT", SamplePositions: []uint32{1, 2, 3, 4}}, true},
		{&sr.TemporalCoords{RangeType: "BEGIN", SamplePositions: []uint32{9}}, true},
		{&sr.TemporalCoords{RangeType: "END", TimeOffsets: []string{"1"}}, true},
		{&sr.TemporalCoords{RangeType: "SEGMENT", SamplePositions: []uint32{1}}, false},
		{&sr.TemporalCoords{RangeType: "MULTISEGMENT", SamplePositions: []uint32{1, 2, 3}}, false},
		{&sr.TemporalCoords{RangeType: "POINT"}, false},
		{&sr.TemporalCoords{RangeType: "POINT", SamplePositions: []uint32{1}, TimeOffsets: []string{"1"}}, false},
		{&sr.TemporalCoords{RangeType: "SPAN", SamplePositions: []uint32{1}}, false},
		{&sr.TemporalCoords{RangeType: "POINT", TimeOffsets: []string{"soon"}}, false},
	} {
		got, err := write(&sr.ContentItem{ValueType: sr.ValueTypeTCoord, TCoord: c.tc})
		if (err == nil) != c.ok {
			t.Errorf("TCOORD %+v: err %v, want ok=%v", c.tc, err, c.ok)
		} else if err == nil && (!reflect.DeepEqual(got.TCoord, c.tc) || len(got.Issues) > 0) {
			t.Errorf("TCOORD back %+v %v, want %+v", got.TCoord, got.Issues, c.tc)
		}
	}

	ref := &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.3"}
	for _, c := range []struct {
		d  *sr.ReferenceDetails
		ok bool
	}{
		{&sr.ReferenceDetails{Frames: []int{1, 5}, Segments: []int{2}}, true},
		{&sr.ReferenceDetails{Frames: []int{0}}, false},
		{&sr.ReferenceDetails{Segments: []int{70000}}, false},
	} {
		got, err := write(&sr.ContentItem{ValueType: sr.ValueTypeImage, Reference: ref, ReferenceDetails: c.d})
		if (err == nil) != c.ok {
			t.Errorf("IMAGE %+v: err %v, want ok=%v", c.d, err, c.ok)
		} else if err == nil && !reflect.DeepEqual(got.ReferenceDetails, c.d) {
			t.Errorf("IMAGE back %+v, want %+v", got.ReferenceDetails, c.d)
		}
	}
}

// TestReadingTypedValuesIsLenient: a Graphic Data that is not a whole number of
// points, a CIRCLE of three points and a TCOORD with two kinds of reference are
// read as far as they go and reported on the item, never refused.
func TestReadingTypedValuesIsLenient(t *testing.T) {
	root := itemDS(t, "", "CONTAINER")
	put(t, root, tag.New(0x0040, 0xA050), dataelem.CS, padded("SEPARATE"))
	odd := itemDS(t, "CONTAINS", "SCOORD")
	put(t, odd, tag.New(0x0070, 0x0023), dataelem.CS, padded("POLYLINE"))
	put(t, odd, tag.New(0x0070, 0x0022), dataelem.FL, append(rawFloats(1, 2, 3, 4, 5), 9, 9))
	circle := itemDS(t, "CONTAINS", "SCOORD")
	put(t, circle, tag.New(0x0070, 0x0023), dataelem.CS, padded("CIRCLE"))
	put(t, circle, tag.New(0x0070, 0x0022), dataelem.FL, rawFloats(1, 2, 3, 4, 5, 6))
	two := itemDS(t, "CONTAINS", "TCOORD")
	put(t, two, tag.New(0x0040, 0xA130), dataelem.CS, padded("POINT"))
	put(t, two, tag.New(0x0040, 0xA132), dataelem.UL, []byte{1, 0, 0, 0})
	put(t, two, tag.New(0x0040, 0xA138), dataelem.DS, padded("1"))
	badFrames := itemDS(t, "CONTAINS", "IMAGE")
	ref := dataset.NewDataset()
	put(t, ref, tag.New(0x0008, 0x1150), dataelem.UI, padded("1.2.840.10008.5.1.4.1.1.2"))
	put(t, ref, tag.New(0x0008, 0x1155), dataelem.UI, padded("1.2.3"))
	put(t, ref, tag.New(0x0008, 0x1160), dataelem.IS, padded("1\\x\\3"))
	put(t, ref, tag.New(0x0062, 0x000B), dataelem.US, []byte{1, 0, 2})
	putSeq(t, badFrames, tag.New(0x0008, 0x1199), ref)
	putSeq(t, root, tag.New(0x0040, 0xA730), odd, circle, two, badFrames)

	tree, err := sr.ReadContentTree(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := tree.Children[0]; len(got.SCoord.Points) != 2 || len(got.Issues) == 0 {
		t.Errorf("odd Graphic Data: %d points, issues %v", len(got.SCoord.Points), got.Issues)
	}
	if got := tree.Children[1]; len(got.SCoord.Points) != 3 || len(got.Issues) != 1 || !strings.Contains(got.Issues[0].Message, "CIRCLE") {
		t.Errorf("a CIRCLE of three points: %v", got.Issues)
	}
	if got := tree.Children[2]; len(got.Issues) != 1 {
		t.Errorf("two kinds of temporal reference: %v", got.Issues)
	}
	got := tree.Children[3]
	if !reflect.DeepEqual(got.ReferenceDetails.Frames, []int{1, 3}) || !reflect.DeepEqual(got.ReferenceDetails.Segments, []int{1}) || len(got.Issues) != 2 {
		t.Errorf("bad frames and segments: %+v, issues %v", got.ReferenceDetails, got.Issues)
	}
	// What was read is still written back as it was.
	out := dataset.NewDataset()
	if err := sr.WriteContentTree(out, tree); err != nil {
		t.Fatalf("a malformed value read and not changed is written as read: %v", err)
	}
	if !bytes.Equal(contentBytes(out, 0), contentBytes(root, 0)) {
		t.Error("the malformed Graphic Data was not written as it was read")
	}
}

// contentBytes is the Graphic Data of the nth child of the root.
func contentBytes(ds *dataset.Dataset, n int) []byte {
	child := ds.Items(tag.New(0x0040, 0xA730))[n]
	elem, _ := child.Get(tag.New(0x0070, 0x0022))
	b, _ := elem.Bytes()
	return b
}
