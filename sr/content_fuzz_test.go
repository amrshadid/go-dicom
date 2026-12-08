package sr_test

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/fuzzseed"
	"github.com/amrshadid/go-dicom/sr"
)

// FuzzReadContentTree fuzzes the reader of an SR document's content tree
// (PS3.3 C.17.3) on bytes read as a file.
//
// The Content Sequences nest to any depth, an item may name any Value Type
// whatever its value attributes hold, and a Referenced Content Item
// Identifier may point anywhere. The reader may refuse the document; what it
// must never do is panic or fail to return, and a tree it returns must be
// one that can be walked, counted and written back as a data set.
//
//	go test ./sr/ -run='^$' -fuzz='^FuzzReadContentTree$' -fuzztime=60s
func FuzzReadContentTree(f *testing.F) {
	for _, data := range fuzzseed.Files(64<<10, "testdata/*.dcm") {
		f.Add(data)
	}
	f.Add(encode(f, buildManifest(codeItem("113000", "DCM", "Of Interest"), 3)))
	f.Add(encode(f, coordsReport(f)))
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
		root, err := sr.ReadContentTree(ds)
		if err == nil && root != nil {
			_ = root.Count()
			root.Walk(func(*sr.ContentItem) bool { return true })
			// The typed values, the rules of an IOD and the writer must hold
			// for whatever the reader made of the bytes.
			for _, class := range []string{"1.2.840.10008.5.1.4.1.1.88.22", "1.2.840.10008.5.1.4.1.1.88.34", ""} {
				_ = root.Validate(class)
			}
			_ = sr.WriteContentTree(dataset.NewDataset(), root)
			// Both renderings must hold for any tree, and the HTML hold no
			// element the document did not put there.
			var page bytes.Buffer
			if err := sr.RenderHTML(&page, root, sr.RenderOptions{Fragment: true}); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(page.String(), "<script") {
				t.Fatalf("a script element in the page: %q", page.String())
			}
			if err := sr.RenderText(io.Discard, root, sr.RenderOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		if report, err := sr.FromDataset(ds); err == nil && report != nil {
			var back *dataset.Dataset
			if back, err = report.ToDataset(); err == nil && back == nil {
				t.Fatal("ToDataset returned nil with no error")
			}
		}
	})
}
