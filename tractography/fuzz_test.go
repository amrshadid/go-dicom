package tractography_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tractography"
)

// FuzzRead fuzzes the reader of Tractography Results on bytes read as a file,
// seeded with the object pydicom builds. The reader may refuse an object; it
// must never panic.
//
//	go test ./tractography/ -run='^$' -fuzz='^FuzzRead$' -fuzztime=60s
func FuzzRead(f *testing.F) {
	python, _ := outsidetools.Python(f)
	path := filepath.Join(f.TempDir(), "tract.dcm")
	outsidetools.RunPython(f, python, script, path)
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
		_, _ = tractography.Read(df.GetDataset())
	})
}
