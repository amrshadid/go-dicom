package seg_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/tag"
)

// rawSegmentation is a segmentation built attribute by attribute, as another
// tool might write it, for the readers to take: rows by columns frames at the
// bits allocated, with one frame for each of the segments given.
func rawSegmentation(t *testing.T, class, typ string, bits, rows, cols int, segments []int, pixels []byte) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	set(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, class)
	set(t, ds, tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.4")
	set(t, ds, tag.New(0x0020, 0x000D), dataelem.UI, "1.2.3")
	set(t, ds, tag.New(0x0028, 0x0010), dataelem.US, uint16(rows))
	set(t, ds, tag.New(0x0028, 0x0011), dataelem.US, uint16(cols))
	set(t, ds, tag.New(0x0028, 0x0100), dataelem.US, uint16(bits))
	set(t, ds, tag.New(0x0028, 0x0008), dataelem.IS, len(segments))
	if typ != "" {
		set(t, ds, tag.New(0x0062, 0x0001), dataelem.CS, typ)
	}
	var items, frames []*dataset.Dataset
	seen := map[int]bool{}
	for _, n := range segments {
		if n != 0 && !seen[n] {
			seen[n] = true
			item := dataset.NewDataset()
			set(t, item, tag.New(0x0062, 0x0004), dataelem.US, uint16(n))
			set(t, item, tag.New(0x0062, 0x0005), dataelem.LO, "S")
			items = append(items, item)
		}
		frame := dataset.NewDataset()
		if n != 0 {
			id := dataset.NewDataset()
			set(t, id, tag.New(0x0062, 0x000B), dataelem.US, uint16(n))
			if err := frame.SetSequence(tag.New(0x0062, 0x000A), id); err != nil {
				t.Fatal(err)
			}
		}
		frames = append(frames, frame)
	}
	if err := ds.SetSequence(tag.New(0x0062, 0x0002), items...); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetSequence(tag.New(0x5200, 0x9230), frames...); err != nil {
		t.Fatal(err)
	}
	set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OB, pixels)
	return ds
}

// TestReadFractionalAndLabelMapFrames: a fractional frame reads as stored
// values and as fractions of Maximum Fractional Value; a label map of 16 bits
// as the labels it holds, which a byte could not.
func TestReadFractionalAndLabelMapFrames(t *testing.T) {
	frac := rawSegmentation(t, seg.SegmentationStorage, "FRACTIONAL", 8, 2, 2, []int{1, 2}, []byte{0, 50, 100, 200, 200, 0, 0, 100})
	set(t, frac, tag.New(0x0062, 0x0010), dataelem.CS, "OCCUPANCY")
	set(t, frac, tag.New(0x0062, 0x000E), dataelem.US, uint16(200))
	s, err := seg.Read(frac)
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != seg.Fractional || s.Fractional != seg.Occupancy || s.MaxFractional != 200 || len(s.Frames) != 2 || len(s.Findings) != 0 {
		t.Fatalf("read %+v", s)
	}
	p, err := s.Pixels(frac)
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := p.Fractions(0); len(f) != 4 || f[1] != 0.25 || f[3] != 1 {
		t.Errorf("fractions %v", f)
	}
	if b, _ := p.Frame(1); len(b) != 4 || b[0] != 200 || b[3] != 100 {
		t.Errorf("frame %v", b)
	}

	// A label map says LABELMAP by its SOP class alone; its frames hold every
	// segment, so no frame names one.
	pixels := []byte{0x01, 0x00, 0x2C, 0x01, 0, 0, 0xFF, 0xFF} // 1, 300, 0, 65535
	labels := rawSegmentation(t, seg.LabelMapSegmentationStorage, "", 16, 2, 2, []int{0}, pixels)
	s, err = seg.Read(labels)
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != seg.LabelMap || len(s.Findings) != 0 {
		t.Fatalf("label map: %v %v", s.Type, s.Findings)
	}
	p, err = s.Pixels(labels)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := p.Labels(0)
	if got[0] != 1 || got[1] != 300 || got[2] != 0 || got[3] != 65535 {
		t.Errorf("labels %v", got)
	}
	if _, err := p.Frame(0); err == nil {
		t.Error("a 16-bit frame was cut as bytes")
	}
	if _, err := p.Labels(1); err == nil {
		t.Error("frame 1 of 1 was found")
	}
}

// TestReadReportsWhatItCannotInterpret: an object the reader cannot take as a
// whole still gives what it could read, with findings, and refuses only what
// is not an image.
func TestReadReportsWhatItCannotInterpret(t *testing.T) {
	odd := rawSegmentation(t, seg.SegmentationStorage, "SURFACE", 1, 2, 2, []int{1, 1}, []byte{0xFF})
	s, err := seg.Read(odd)
	if err != nil {
		t.Fatalf("an unknown type is a finding, not an error: %v", err)
	}
	if s.Type != 0 || len(s.Segments) != 1 || len(s.Frames) != 2 {
		t.Errorf("read %+v", s)
	}
	found := ""
	for _, f := range s.Findings {
		found += f.String() + "\n"
	}
	if !strings.Contains(found, "SURFACE") {
		t.Errorf("findings %q", found)
	}

	noSize := rawSegmentation(t, seg.SegmentationStorage, "BINARY", 1, 2, 2, []int{1}, []byte{1})
	noSize.Remove(tag.New(0x0028, 0x0010))
	s, err = seg.Read(noSize)
	if err == nil || s == nil || len(s.Segments) != 1 || s.Type != seg.Binary {
		t.Errorf("no Rows: the error is %v and the result %+v", err, s)
	}
	if _, err := seg.Read(nil); err == nil {
		t.Error("a nil data set was read")
	}

	// A segment of a frame that the Segment Sequence does not describe, and a
	// frame with no Segment Identification at all, are findings.
	dangling := rawSegmentation(t, seg.SegmentationStorage, "BINARY", 1, 2, 2, []int{1, 0}, []byte{0xFF})
	frames := dangling.Items(tag.New(0x5200, 0x9230))
	set(t, frames[0].FirstItem(tag.New(0x0062, 0x000A)), tag.New(0x0062, 0x000B), dataelem.US, uint16(9))
	s, _ = seg.Read(dangling)
	if len(s.Findings) < 2 {
		t.Errorf("findings %v", s.Findings)
	}
}

// TestNumberOfFramesIsNotBelievedBeyondThePixelData: a Number of Frames of four
// billion on a few bytes of pixels is read as the frames the bytes hold, at once,
// with a finding, and not as four billion frames.
func TestNumberOfFramesIsNotBelievedBeyondThePixelData(t *testing.T) {
	ds := rawSegmentation(t, seg.SegmentationStorage, "BINARY", 1, 2, 2, []int{1, 1}, []byte{0xFF})
	set(t, ds, tag.New(0x0028, 0x0008), dataelem.IS, "4000000000")
	s, err := seg.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Frames) > 2 || len(s.Findings) == 0 {
		t.Errorf("%d frames, findings %v", len(s.Frames), s.Findings)
	}
}

// TestTiledFramesAreReadWithTheirPlaceInTheMatrix: a TILED_FULL frame carries
// the column and row of its first pixel in the Total Pixel Matrix (Plane
// Position (Slide)) and no patient position.
func TestTiledFramesAreReadWithTheirPlaceInTheMatrix(t *testing.T) {
	ds := rawSegmentation(t, seg.SegmentationStorage, "BINARY", 1, 2, 2, []int{1, 1}, []byte{0xFF})
	set(t, ds, tag.New(0x0020, 0x9311), dataelem.CS, "TILED_FULL")
	for i, f := range ds.Items(tag.New(0x5200, 0x9230)) {
		slide := dataset.NewDataset()
		set(t, slide, tag.New(0x0048, 0x021E), dataelem.SL, int32(1+2*i))
		set(t, slide, tag.New(0x0048, 0x021F), dataelem.SL, int32(1))
		if err := f.SetSequence(tag.New(0x0048, 0x021A), slide); err != nil {
			t.Fatal(err)
		}
	}
	s, err := seg.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if s.Organization != "TILED_FULL" || s.Frames[0].Tile == nil || *s.Frames[0].Tile != [2]int{1, 1} || *s.Frames[1].Tile != [2]int{3, 1} {
		t.Errorf("tiles %+v %+v", s.Frames[0].Tile, s.Frames[1].Tile)
	}
	if s.Frames[0].Position != nil {
		t.Error("a tiled frame was given a patient position")
	}
	if len(s.Findings) != 0 {
		t.Errorf("findings %v", s.Findings)
	}
}

// TestMapToSourcesSettlesReferenceAndGeometry: a frame whose reference and plane
// agree is mapped by both; one with only a plane, by geometry; one whose plane
// is on another source than it names, or that fits two sources, is a conflict
// with a finding, and is not cut as a plane of either.
func TestMapToSourcesSettlesReferenceAndGeometry(t *testing.T) {
	sources := mrSeries(t)
	ds, err := seg.New(sources, lPlanes(sources), baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	frames := ds.Items(tag.New(0x5200, 0x9230))
	frames[1].Remove(tag.New(0x0008, 0x9124)) // frame 2 keeps only its plane
	other := frames[2].FirstItem(tag.New(0x0008, 0x9124)).FirstItem(tag.New(0x0008, 0x2112))
	set(t, other, tag.New(0x0008, 0x1155), dataelem.UI, sopUID(sources[9])) // frame 3 names slice 9, lies on slice 6

	s, err := seg.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MapToSources(sources, seg.Tolerance{}); err != nil {
		t.Fatal(err)
	}
	want := []seg.Mapping{seg.MappedByBoth, seg.MappedByGeometry, seg.MappedConflict}
	for i, w := range want {
		if s.Frames[i].MappedBy != w {
			t.Errorf("frame %d is %s, want %s", i+1, s.Frames[i].MappedBy, w)
		}
	}
	if len(s.Findings) == 0 || !strings.Contains(s.Findings[len(s.Findings)-1].Message, "Derivation Image Sequence names") {
		t.Errorf("findings %v", s.Findings)
	}
	if got := s.FramesFor(1, seg.SourceFrame{SOPInstanceUID: sopUID(sources[6])}); len(got) != 0 {
		t.Errorf("a frame in conflict was cut for slice 6: %v", got)
	}
	if got := s.FramesFor(1, seg.SourceFrame{SOPInstanceUID: sopUID(sources[5])}); len(got) != 1 || got[0] != 1 {
		t.Errorf("frames of slice 5 by geometry: %v", got)
	}

	// Two sources on one plane: the geometry fits both.
	twin := mrSeries(t)
	set(t, twin[5], tag.New(0x0020, 0x0032), dataelem.DS, slicePositionList(4))
	frames[1].Remove(tag.New(0x0008, 0x9124))
	frames[0].Remove(tag.New(0x0008, 0x9124))
	s, _ = seg.Read(ds)
	if err := s.MapToSources(twin, seg.Tolerance{}); err != nil {
		t.Fatal(err)
	}
	if s.Frames[0].MappedBy != seg.MappedConflict || len(s.Frames[0].GeometrySources) != 2 {
		t.Errorf("frame 1 on two sources: %s %v", s.Frames[0].MappedBy, s.Frames[0].GeometrySources)
	}
}

func slicePositionList(k int) []float64 {
	p := slicePosition(k)
	return p[:]
}

// A Number of Frames with nothing behind it, no pixel data and no
// per-frame items, is read as one frame, and one on a large 1-bit image of
// 1 by 1 frames is held to maxFramesWithoutItems: before 1.13 the first
// allocated past 3.8 GB and the second 8.7 GB.
func TestNumberOfFramesWithNothingBehindItAllocatesNothing(t *testing.T) {
	ds := rawSegmentation(t, seg.SegmentationStorage, "BINARY", 1, 2, 2, []int{1, 1}, []byte{0xFF})
	ds.Remove(tag.New(0x5200, 0x9230))
	ds.Remove(tag.New(0x7FE0, 0x0010))
	set(t, ds, tag.New(0x0028, 0x0008), dataelem.IS, "2147483647")
	s, err := seg.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Frames) != 1 {
		t.Errorf("no pixel data: %d frames, want 1", len(s.Frames))
	}

	ds = rawSegmentation(t, seg.SegmentationStorage, "BINARY", 1, 1, 1, []int{1}, make([]byte, 1<<20))
	ds.Remove(tag.New(0x5200, 0x9230))
	set(t, ds, tag.New(0x0028, 0x0008), dataelem.IS, "8388608")
	if s, err = seg.Read(ds); err != nil {
		t.Fatal(err)
	}
	if len(s.Frames) > 1<<16 || len(s.Findings) == 0 {
		t.Errorf("8 million 1-bit frames of one pixel: %d frames read, findings %v", len(s.Frames), s.Findings)
	}
}
