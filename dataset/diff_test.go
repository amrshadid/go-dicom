package dataset

import (
	"bytes"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

func diffAdd(t *testing.T, ds *Dataset, elems ...*dataelem.DataElement) *Dataset {
	t.Helper()
	for _, e := range elems {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

func diffSeq(t *testing.T, ds *Dataset, at tag.Tag, items ...*Dataset) {
	t.Helper()
	seq := sequence.New()
	for _, it := range items {
		if err := seq.Append(it); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.AddSequence(at, seq); err != nil {
		t.Fatal(err)
	}
}

func el(t tag.Tag, vr dataelem.VR, v any) *dataelem.DataElement {
	return dataelem.NewDataElement(t, vr, v)
}

func diffPaths(diffs []Difference) string {
	var parts []string
	for _, d := range diffs {
		parts = append(parts, d.Kind.String()+" "+d.Path)
	}
	return strings.Join(parts, "; ")
}

func TestDiffKindsAndPaths(t *testing.T) {
	name, age, seriesUID := tag.New(0x0010, 0x0010), tag.New(0x0010, 0x1010), tag.New(0x0020, 0x000E)
	refSeries := tag.New(0x0008, 0x1115)
	a := diffAdd(t, NewDataset(), el(name, dataelem.PN, "Doe^John"), el(age, dataelem.AS, "045Y"))
	b := diffAdd(t, NewDataset(), el(name, dataelem.PN, "Smith^Jane"), el(tag.New(0x0012, 0x0062), dataelem.CS, "YES"))
	itemA, itemB := diffAdd(t, NewDataset(), el(seriesUID, dataelem.UI, "1.2")), diffAdd(t, NewDataset(), el(seriesUID, dataelem.UI, "1.3"))
	diffSeq(t, a, refSeries, itemA)
	diffSeq(t, b, refSeries, itemB, NewDataset())

	got := Diff(a, b, DiffOptions{})
	// Tag order: (0008,1115) before (0010,0010).
	want := "changed ReferencedSeriesSequence[0].SeriesInstanceUID; added ReferencedSeriesSequence[1]; " +
		"changed PatientName; removed PatientAge; added PatientIdentityRemoved"
	if diffPaths(got) != want {
		t.Fatalf("got  %s\nwant %s", diffPaths(got), want)
	}
	if got[1].Item == nil || *got[1].Item != 1 || got[1].Tag != refSeries || got[1].B == nil || got[1].A != nil {
		t.Errorf("a missing item does not say which: %+v", got[1])
	}
	c := got[2]
	if !c.ValueChanged || c.VRChanged || c.A == nil || c.B == nil || c.FirstDifference != 0 {
		t.Errorf("a changed name: %+v", c)
	}
	if got[3].A == nil || got[3].B != nil || got[4].A != nil || got[4].B == nil {
		t.Errorf("removed and added carry the element of the side that has it: %+v %+v", got[3], got[4])
	}
}

func TestDiffEqualAndNil(t *testing.T) {
	mk := func() *Dataset {
		ds := diffAdd(t, NewDataset(), el(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^John"), el(tag.New(0x0028, 0x0010), dataelem.US, uint16(64)))
		diffSeq(t, ds, tag.New(0x0008, 0x1115), diffAdd(t, NewDataset(), el(tag.New(0x0020, 0x000E), dataelem.UI, "1.2")))
		return ds
	}
	if d := Diff(mk(), mk(), DiffOptions{}); d != nil {
		t.Errorf("equal data sets differ: %s", diffPaths(d))
	}
	if d := Diff(nil, nil, DiffOptions{}); d != nil {
		t.Errorf("two nil data sets differ: %s", diffPaths(d))
	}
	if got := diffPaths(Diff(nil, mk(), DiffOptions{})); !strings.HasPrefix(got, "added ReferencedSeriesSequence") {
		t.Errorf("nil against a data set: %s", got)
	}
}

// What a value means is compared, not how it is held or padded.
func TestDiffComparesMeaning(t *testing.T) {
	rows := tag.New(0x0028, 0x0010)
	a := diffAdd(t, NewDataset(),
		el(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^John "),
		el(rows, dataelem.US, uint16(64)),
		el(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3\x00"))
	b := diffAdd(t, NewDataset(),
		el(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^John"),
		el(rows, dataelem.US, 64),
		el(tag.New(0x0008, 0x0018), dataelem.UI, []string{"1.2.3"}))
	if d := Diff(a, b, DiffOptions{}); d != nil {
		t.Errorf("padding or Go type made a difference: %s", diffPaths(d))
	}
	diffAdd(t, b, el(rows, dataelem.US, 65))
	d := Diff(a, b, DiffOptions{})
	if len(d) != 1 || !d[0].ValueChanged || d[0].VRChanged {
		t.Errorf("a number that changed: %+v", d)
	}
}

func TestDiffVR(t *testing.T) {
	at := tag.New(0x0020, 0x0013)
	a := diffAdd(t, NewDataset(), el(at, dataelem.IS, "7"))
	b := diffAdd(t, NewDataset(), el(at, dataelem.LO, "7"))
	d := Diff(a, b, DiffOptions{})
	if len(d) != 1 || !d[0].VRChanged || d[0].ValueChanged {
		t.Fatalf("a VR that changed: %+v", d)
	}
	if d := Diff(a, b, DiffOptions{IgnoreVR: true}); d != nil {
		t.Errorf("IgnoreVR: %s", diffPaths(d))
	}
	// An Implicit VR file states no VR: what the reader gave is not compared.
	b.SetTransferSyntaxUID(implicitVRLittleEndianUID)
	if d := Diff(a, b, DiffOptions{}); d != nil {
		t.Errorf("implicit VR: %s", diffPaths(d))
	}
	// A sequence against a plain element.
	c := NewDataset()
	diffSeq(t, c, at, NewDataset())
	if d := Diff(a, c, DiffOptions{}); len(d) != 1 || !d[0].VRChanged {
		t.Errorf("sequence against element: %+v", d)
	}
}

func TestDiffPrivateElementsAreNamedByTheirCreator(t *testing.T) {
	mk := func(block uint16, value string) *Dataset {
		return diffAdd(t, NewDataset(),
			el(tag.New(0x0009, block), dataelem.LO, "ACME 1.0"),
			el(tag.New(0x0009, block<<8|0x01), dataelem.LO, value))
	}
	// The two reserve different blocks for the same creator.
	got := Diff(mk(0x10, "a"), mk(0x11, "b"), DiffOptions{})
	// (0009,1001) is only in A and (0009,1101) only in B: the blocks differ.
	if len(got) < 2 {
		t.Fatalf("%s", diffPaths(got))
	}
	same := Diff(mk(0x10, "a"), mk(0x10, "b"), DiffOptions{})
	if len(same) != 1 || same[0].Path != `(0009,xx01,"ACME 1.0")` {
		t.Fatalf("got %+v", same)
	}
	if d := Diff(mk(0x10, "a"), mk(0x10, "b"), DiffOptions{IgnorePrivate: true}); d != nil {
		t.Errorf("IgnorePrivate: %s", diffPaths(d))
	}
}

func TestDiffIgnores(t *testing.T) {
	name, id := tag.New(0x0010, 0x0010), tag.New(0x0010, 0x0020)
	itemTag := tag.New(0x0020, 0x000E)
	mk := func(n, i, u string) *Dataset {
		ds := diffAdd(t, NewDataset(), el(name, dataelem.PN, n), el(id, dataelem.LO, i), el(tag.New(0x0002, 0x0003), dataelem.UI, u))
		diffSeq(t, ds, tag.New(0x0008, 0x1115), diffAdd(t, NewDataset(), el(itemTag, dataelem.UI, n)))
		return ds
	}
	a, b := mk("A", "1", "1.2"), mk("B", "2", "1.3")
	if got := diffPaths(Diff(a, b, DiffOptions{IgnoreTags: []tag.Tag{name}})); !strings.Contains(got, "MediaStorageSOPInstanceUID") ||
		strings.Contains(got, "PatientName") {
		t.Errorf("one tag ignored: %s", got)
	}
	if got := Diff(a, b, DiffOptions{IgnoreTags: []tag.Tag{name, itemTag, id}, IgnoreGroups: []uint16{2}}); got != nil {
		t.Errorf("everything ignored, still %s", diffPaths(got))
	}
	// An ignored tag is left out inside items too.
	got := Diff(a, b, DiffOptions{IgnoreTags: []tag.Tag{itemTag}, IgnoreGroups: []uint16{2}})
	if strings.Contains(diffPaths(got), "SeriesInstanceUID") {
		t.Errorf("ignored inside an item: %s", diffPaths(got))
	}
}

func TestDiffValuesLeftInAFileAreStreamed(t *testing.T) {
	px := tag.New(0x7FE0, 0x0010)
	content := make([]byte, 3*diffChunk+5)
	for i := range content {
		content[i] = byte(i)
	}
	other := bytes.Clone(content)
	other[2*diffChunk+7] ^= 0xFF
	mk := func() *Dataset { return NewDataset() }
	a := diffAdd(t, mk(), el(px, dataelem.OB, dataelem.ValueInFile{Offset: 10, Length: int64(len(content))}))
	b := diffAdd(t, mk(), el(px, dataelem.OB, dataelem.ValueInFile{Offset: 0, Length: int64(len(content))}))
	fileA := append(make([]byte, 10), content...)
	fileB := other

	got := Diff(a, b, DiffOptions{SourceA: bytes.NewReader(fileA), SourceB: bytes.NewReader(fileB)})
	if len(got) != 1 || !got[0].ValueChanged || got[0].FirstDifference != int64(2*diffChunk+7) || got[0].Err != nil {
		t.Fatalf("got %+v", got)
	}
	if got := Diff(a, b, DiffOptions{SourceA: bytes.NewReader(fileA), SourceB: bytes.NewReader(content)}); got != nil {
		t.Errorf("equal bytes at different offsets: %+v", got)
	}
	// One value shorter than the other.
	short := diffAdd(t, mk(), el(px, dataelem.OB, dataelem.ValueInFile{Offset: 0, Length: int64(len(content) - 3)}))
	got = Diff(a, short, DiffOptions{SourceA: bytes.NewReader(fileA), SourceB: bytes.NewReader(content)})
	if len(got) != 1 || got[0].FirstDifference != int64(len(content)-3) {
		t.Errorf("a shorter value: %+v", got)
	}
	// Without the source nothing can be said, and it is said.
	got = Diff(a, b, DiffOptions{})
	if len(got) != 1 || got[0].Err == nil {
		t.Errorf("no source: %+v", got)
	}
}
