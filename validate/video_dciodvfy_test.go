package validate_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/testvideo"
	"github.com/amrshadid/go-dicom/validate"
)

// TestVideoInstancesPassDciodvfy: the Video Endoscopic instances the video
// tests check are what dciodvfy and the checker here find no error in, so
// the findings planted in them are the only ones.
//
// The syntaxes are the non-fragmentable MPEG-2 and H.264 ones: the pinned
// dicom3tools snapshot reads Pixel Data of undefined length under the
// fragmentable H.264 syntaxes and HEVC as not encapsulated ("Undefined
// value length of other byte/word element is illegal in non-encapsulated
// transfer syntax") and stops there.
func TestVideoInstancesPassDciodvfy(t *testing.T) {
	outsidetools.Dciodvfy(t)
	for _, c := range []struct{ name, syntax string }{
		{"mpeg2.ts", testvideo.MPEG2MPML},
		{"mpeg2.mpg", testvideo.MPEG2MPML},
		{"avc.ts", testvideo.MPEG4HP41},
		{"avc.mp4", testvideo.MPEG4HP41},
	} {
		ds := testvideo.Instance(t, "1.2.3.4", c.syntax, testvideo.Stream(t, c.name), 1)
		path := filepath.Join(t.TempDir(), "video.dcm")
		if err := os.WriteFile(path, testvideo.File(t, ds), 0o644); err != nil {
			t.Fatal(err)
		}
		result := outsidetools.Verify(t, path)
		if !result.Known || len(result.Errors) != 0 {
			t.Errorf("%s: dciodvfy: %s", c.name, result.Output)
		}
		report, err := validate.Dataset(ds)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range report.Findings {
			if f.Severity == validate.Error {
				t.Errorf("%s: %s %s: %s", c.name, f.Path, f.Rule, f.Message)
			}
		}
	}
}
