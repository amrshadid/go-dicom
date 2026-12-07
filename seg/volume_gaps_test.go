package seg_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/volume"
)

// TestFromVolumeOnASeriesWithMissingSlices: a series that lacks slices 2 and 8 is
// one volume with unequal distances; the segmentation made on it holds the mark
// on slices 4 to 6 by source, and reads back on its stack.
func TestFromVolumeOnASeriesWithMissingSlices(t *testing.T) {
	all := mrSeries(t)
	var series []*dataset.Dataset
	for k, ds := range all {
		if k != 2 && k != 8 {
			series = append(series, ds)
		}
	}
	files := shuffled(series, 3)
	v, err := volume.Assemble(files, volume.Options{})
	if err != nil || v.Regular || len(v.Frames) != mrSlices-2 {
		t.Fatalf("%+v, %v", v, err)
	}
	numbers := sliceNumbers(all)
	ds, err := seg.FromVolume(files, v, map[int]seg.MaskVolume{1: stackMask(t, v, files, numbers)}, baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	masks := masksBySource(t, back, series, 1)
	for _, src := range series {
		k := numbers[sopUID(src)]
		want := make([]byte, mrRows*mrCols)
		if k >= 4 && k <= 6 {
			want = lMask(k)
		}
		if !bytes.Equal(masks[sopUID(src)], want) {
			t.Fatalf("slice %d: not the mark", k)
		}
	}
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Pixels(back)
	if err != nil {
		t.Fatal(err)
	}
	mv, err := p.Volume(1, v, files)
	if err != nil {
		t.Fatal(err)
	}
	want := stackMask(t, v, files, numbers)
	for k := range v.Frames {
		plane, _ := mv.Plane(k)
		expected, _ := want.Plane(k)
		if !bytes.Equal(plane, expected) {
			t.Fatalf("slice %d of the volume read back is not the mask given", k)
		}
	}
}
