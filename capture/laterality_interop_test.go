package capture_test

import (
	"image"
	"testing"

	"github.com/amrshadid/go-dicom/capture"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// TestPairedBodyPartPassesDciodvfyWithLaterality: with a paired Body Part
// Examined Laterality is required and written, so the verifier has nothing to
// say about it, with and without a side.
func TestPairedBodyPartPassesDciodvfyWithLaterality(t *testing.T) {
	outsidetools.Dciodvfy(t)
	for _, side := range []string{"", "R"} {
		o := opts()
		o.BodyPartExamined, o.Laterality = "KNEE", side
		ds, err := capture.FromImages([]image.Image{gray8(4, 4, 1)}, []*dataset.Dataset{source()}, o)
		if err != nil {
			t.Fatal(err)
		}
		result := outsidetools.Verify(t, writeFile(t, "knee"+side+".dcm", ds))
		for _, e := range result.Errors {
			t.Errorf("KNEE side %q: dciodvfy: %s", side, e)
		}
	}
}
