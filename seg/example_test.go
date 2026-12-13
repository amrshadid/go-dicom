package seg_test

import (
	"fmt"

	"github.com/amrshadid/go-dicom/seg"
)

// Example_fromSeries marks an asymmetric L-shaped region on three slices of a
// 12-slice MR series and writes a one-segment BINARY segmentation of it.
//
// The series is 48 rows by 64 columns, 0.8 mm by 0.8 mm pixels, slices 2.5 mm
// apart, lying rotated 15 degrees about z so that a flipped overlay can be
// told from a right one. The mark is an L whose extent differs on each of the
// slices it lies on (4, 5 and 6, counting from 0).
//
// What New assumes of its input: every plane names the source data set it lies
// on, and the frame of it for an enhanced multi-frame source; a mask has
// Rows*Columns values, 0 or 1; the sources are one patient's one study in one
// frame of reference, with Image Position (Patient), Image Orientation (Patient)
// and Pixel Spacing. The order the files came in, or the planes were given in,
// is never used. The geometry supported is that of the sources: any
// orientation, slices at any positions, and when the sources' orientations
// differ each frame carries its own.
func Example_fromSeries() {
	series := mrSeries(panicT{}) // in file order; any order would do
	opts := baseOptions()

	ds, err := seg.New(series, lPlanes(series), opts)
	if err != nil {
		fmt.Println(err)
		return
	}
	s, _ := seg.Read(ds)
	fmt.Printf("%s, %d segment, %d frames of %d by %d, overlap %s\n",
		s.Type, len(s.Segments), len(s.Frames), s.Rows, s.Columns, s.SegmentsOverlap)
	for _, f := range s.Frames {
		fmt.Printf("frame %d: segment %d on %s, z %.1f\n", f.Number, f.Segment, f.Sources[0].SOPInstanceUID[len(f.Sources[0].SOPInstanceUID)-2:], f.Position[2])
	}

	// A mask of the wrong size is refused, and the error says which plane and why.
	bad := lPlanes(series)
	bad[0].Planes[1].Mask = bad[0].Planes[1].Mask[:100]
	_, err = seg.New(series, bad, opts)
	fmt.Println(err)

	// Output:
	// BINARY, 1 segment, 3 frames of 48 by 64, overlap NO
	// frame 1: segment 1 on .5, z -10.0
	// frame 2: segment 1 on .6, z -7.5
	// frame 3: segment 1 on .7, z -5.0
	// seg: plane 1: the mask has 100 values; source 1.2.826.0.1.3680043.8.498.1.6 is 48 by 64, which is 3072
}
