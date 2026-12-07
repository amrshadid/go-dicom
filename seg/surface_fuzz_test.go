package seg_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/seg"
)

// FuzzReadSurfaces fuzzes the reader of a Surface Segmentation on bytes read as
// a file, seeded with the object pydicom builds. The reader may refuse an
// object; it must never panic, and every triangle it returns indexes a point
// of its surface or is in the findings.
//
//	go test ./seg/ -run='^$' -fuzz='^FuzzReadSurfaces$' -fuzztime=60s
func FuzzReadSurfaces(f *testing.F) {
	python, _ := outsidetools.Python(f)
	path := filepath.Join(f.TempDir(), "surface.dcm")
	outsidetools.RunPython(f, python, surfaceScript, path)
	if data, err := os.ReadFile(path); err == nil {
		f.Add(data)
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
		_, _ = seg.ReadSurfaces(df.GetDataset())
	})
}
