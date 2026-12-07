package multiframe_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// claimFrames returns an enhanced instance whose images are one sample each
// and whose Number of Frames is frames, with the Pixel Data to hold that many.
func claimFrames(t *testing.T, frames int, pixelBytes int) *dataset.Dataset {
	t.Helper()
	var series []*dataset.Dataset
	for i := 1; i <= 3; i++ {
		series = append(series, ctImage(t, i, float64(i)*2.5))
	}
	enh, err := multiframe.ToEnhanced(series, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	set := func(g, e uint16, vr dataelem.VR, v any) {
		if err := enh.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	set(0x0028, 0x0008, dataelem.IS, strconv.Itoa(frames))
	set(0x0028, 0x0010, dataelem.US, []byte{1, 0})
	set(0x0028, 0x0011, dataelem.US, []byte{1, 0})
	set(0x7FE0, 0x0010, dataelem.OW, make([]byte, pixelBytes))
	enh.Remove(tag.New(0x5200, 0x9230)) // Per-Frame Functional Groups Sequence
	return enh
}

// TestToClassicBoundsItsWorkByTheData proves that a Number of Frames the data
// can hold, but that would copy the instance's attributes into a hundred
// thousand images, is refused with an error rather than built: the file
// below is 200 kB and its conversion used to take 3.4 GB. A count more than
// the Pixel Data holds, and one beyond what an int can hold, are refused too.
func TestToClassicBoundsItsWorkByTheData(t *testing.T) {
	for _, tc := range []struct {
		name          string
		frames, bytes int
	}{
		{"holds the frames but costs too much", 100000, 200000},
		{"more than the pixel data holds", 100000, 2000},
		{"more than an int", 4294967295, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enh := claimFrames(t, tc.frames, tc.bytes)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			out, err := multiframe.ToClassic(enh, multiframe.Options{})
			runtime.ReadMemStats(&after)
			if err == nil || out != nil {
				t.Fatalf("converted %d frames of a %d byte pixel data", tc.frames, tc.bytes)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "frames") {
				t.Errorf("error %q does not name the frames", err)
			}
			if grown := (after.TotalAlloc - before.TotalAlloc) >> 20; grown > 64 {
				t.Errorf("refusing used %d MiB", grown)
			}
		})
	}
}

// TestToClassicWithAnEmptyPerFrameSequence proves that a Per-Frame Functional
// Groups Sequence present with no items is read as one that is absent, not
// indexed: it was a panic, found by fuzzing.
func TestToClassicWithAnEmptyPerFrameSequence(t *testing.T) {
	enh := claimFrames(t, 1, 2)
	if err := enh.Add(dataelem.NewDataElement(tag.New(0x5200, 0x9230), dataelem.SQ, sequence.New())); err != nil {
		t.Fatal(err)
	}
	out, err := multiframe.ToClassic(enh, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Instances) != 1 {
		t.Errorf("%d images, want 1", len(out.Instances))
	}
}

// TestToClassicConvertsAFewThousandFrames proves the bound is not met by an
// image of a size that exists: 2000 frames still convert.
func TestToClassicConvertsAFewThousandFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("converts 2000 images")
	}
	enh := claimFrames(t, 2000, 4000)
	out, err := multiframe.ToClassic(enh, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Instances) != 2000 {
		t.Errorf("%d images, want 2000", len(out.Instances))
	}
}
