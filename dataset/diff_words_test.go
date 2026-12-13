package dataset

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// Words of a bulk value are the other way round in a big endian file, and
// are the same pixels. They are compared as they mean, a byte swap not being a
// difference.
func TestDiffSwapsTheWordsOfABigEndianFile(t *testing.T) {
	little := []byte{1, 0, 2, 0, 3, 0, 4, 0, 9}
	big := []byte{0, 1, 0, 2, 0, 3, 0, 4, 9}
	at, err := streamsDiffer(bytes.NewReader(little), bytes.NewReader(big), 1, 2)
	if err != nil || at != -1 {
		t.Fatalf("the same words in two byte orders differ at %d (%v)", at, err)
	}
	at, _ = streamsDiffer(bytes.NewReader(little), bytes.NewReader(big), 1, 1)
	if at != 0 {
		t.Fatalf("without the swap they differ at byte 0, got %d", at)
	}
	swapped := bytes.Clone(big)
	swapWords(swapped, 4)
	if !bytes.Equal(swapped[:4], []byte{2, 0, 1, 0}) || swapped[8] != 9 {
		t.Errorf("swapWords(4) = %v", swapped)
	}

	// Through Diff: OW is reversed in two-byte words on the big endian side.
	px := tag.New(0x7FE0, 0x0010)
	a := diffAdd(t, NewDataset(), el(px, dataelem.OW, dataelem.ValueInFile{Offset: 0, Length: 8}))
	b := diffAdd(t, NewDataset(), el(px, dataelem.OW, dataelem.ValueInFile{Offset: 0, Length: 8}))
	opts := DiffOptions{SourceA: bytes.NewReader(little[:8]), SourceB: bytes.NewReader(big[:8]), BigEndianB: true}
	if got := Diff(a, b, opts); got != nil {
		t.Errorf("big endian copy differs: %+v", got)
	}
	opts.BigEndianB = false
	if got := Diff(a, b, opts); len(got) != 1 || got[0].FirstDifference != 0 {
		t.Errorf("without BigEndianB: %+v", got)
	}
}

func TestDiffSteps(t *testing.T) {
	seriesUID := tag.New(0x0020, 0x000E)
	ref := tag.New(0x0008, 0x1115)
	a, b := NewDataset(), NewDataset()
	diffSeq(t, a, ref, diffAdd(t, NewDataset(), el(seriesUID, dataelem.UI, "1.2")))
	diffSeq(t, b, ref, diffAdd(t, NewDataset(), el(seriesUID, dataelem.UI, "1.3")), NewDataset())
	got := Diff(a, b, DiffOptions{})
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if s := got[0].Steps; len(s) != 2 || s[0] != (PathStep{Tag: ref, Item: 0}) || s[1] != (PathStep{Tag: seriesUID, Item: -1}) {
		t.Errorf("steps of a nested element: %+v", s)
	}
	if s := got[1].Steps; len(s) != 1 || s[0] != (PathStep{Tag: ref, Item: 1}) {
		t.Errorf("steps of a missing item: %+v", s)
	}
}
