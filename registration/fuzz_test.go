package registration_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/registration"
)

// FuzzReaders fuzzes the three readers on bytes read as a file, seeded with the
// objects pydicom builds. A reader may refuse an object; none may panic, and
// the vectors of a grid, read when asked, must be as long as the grid says or
// an error.
//
//	go test ./registration/ -run='^$' -fuzz='^FuzzReaders$' -fuzztime=60s
func FuzzReaders(f *testing.F) {
	python, _ := outsidetools.Python(f)
	dir := f.TempDir()
	outsidetools.RunPython(f, python, script, dir)
	for _, name := range []string{"reg.dcm", "def.dcm", "fid.dcm"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			f.Add(data)
		}
	}
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil || df == nil {
			return
		}
		ds := df.GetDataset()
		if r, err := registration.ReadSpatialRegistration(ds); err == nil {
			for _, reg := range r.Registrations {
				_ = reg.Matrix()
			}
		}
		if r, err := registration.ReadDeformableRegistration(ds); err == nil {
			for _, d := range r.Registrations {
				for _, g := range d.Grids {
					if v, err := g.Vectors(); err == nil && len(v) != g.Dimensions[0]*g.Dimensions[1]*g.Dimensions[2] {
						t.Fatalf("%d vectors for a grid of %v", len(v), g.Dimensions)
					}
				}
			}
		}
		_, _ = registration.ReadFiducials(ds)
	})
}
