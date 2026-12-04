package dicomweb

import (
	"net/http"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// TestSearchIncludeFieldAllAsksForMore: includefield=all was skipped, so a
// search with it asked the archive for the default attributes alone and
// Study Description, which includefield=StudyDescription returns, did not
// come back (PS3.18 8.3.4.3). It now asks for the attributes of each level
// the search returns, and the archive answers with those it holds; nothing
// of a level below the search's is asked for.
func TestSearchIncludeFieldAllAsksForMore(t *testing.T) {
	cases := []struct {
		path string
		want []tag.Tag
		not  []tag.Tag
	}{
		{"/studies?includefield=all", []tag.Tag{tagStudyDescription, tag.New(0x0010, 0x1010)},
			[]tag.Tag{tagModality, tagSOPInstanceUID}},
		{"/studies/1.2.3/series?includefield=all", []tag.Tag{tagModality, tag.New(0x0018, 0x0015)},
			[]tag.Tag{tagStudyDescription, tagSOPInstanceUID}},
		{"/instances?includefield=all", []tag.Tag{tagStudyDescription, tag.New(0x0018, 0x0015),
			tag.New(0x0008, 0x0008)}, nil},
	}
	for _, c := range cases {
		backend := &recorder{}
		response, body := get(t, backend, c.path)
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("%s: status %d: %s", c.path, response.StatusCode, body)
		}
		for _, at := range c.want {
			if got, ok := asked(t, backend.asked, at); !ok || got != "" {
				t.Errorf("%s: %s asked %q (present %v), want it asked for", c.path, at, got, ok)
			}
		}
		for _, at := range c.not {
			if _, ok := asked(t, backend.asked, at); ok {
				t.Errorf("%s: %s is asked for", c.path, at)
			}
		}
	}
}

// TestMetadataLeavesTrailingPaddingOut: Data Set Trailing Padding
// (FFFC,FFFC) is no attribute of the instance (PS3.10 7.2), and the metadata
// carried it as an OB value.
func TestMetadataLeavesTrailingPaddingOut(t *testing.T) {
	ds := image(t, "1.2.3.6")
	if err := ds.Add(dataelem.NewDataElement(tag.New(0xFFFC, 0xFFFC), dataelem.OB, make([]byte, 16))); err != nil {
		t.Fatal(err)
	}
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.6", file)

	response, body := get(t, backend, "/studies/1.2.3.100/metadata")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	results := decode(t, body)
	if len(results) != 1 {
		t.Fatalf("%d results", len(results))
	}
	if _, ok := results[0]["FFFCFFFC"]; ok {
		t.Error("the metadata carries the trailing padding")
	}
	if _, ok := results[0]["7FE00010"]; !ok {
		t.Error("the metadata no longer names the pixel data")
	}
}
