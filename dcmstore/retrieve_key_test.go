package dcmstore_test

import (
	"context"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// TestARetrievalNamesWhatItRetrieves: a C-MOVE or C-GET whose identifier
// gives no value for the unique key of its level is refused with A900
// (PS3.4 C.4.2.2.1). It was taken as every instance the archive held, so
// one request, or a requestor's bug, moved the whole archive (R4 review).
// Other keys beside the unique key are matched as before.
func TestARetrievalNamesWhatItRetrieves(t *testing.T) {
	ctx := context.Background()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, i := range corpus {
		if _, err := store.Store(ctx, i.dataset()); err != nil {
			t.Fatal(err)
		}
	}
	h := dcmstore.NewHandler(store)
	study, series, sop := tag.New(0x0020, 0x000D), tag.New(0x0020, 0x000E), tag.New(0x0008, 0x0018)
	cases := []struct {
		name  string
		level string
		keys  map[tag.Tag]string
		want  int // -1: refused
	}{
		{"the level alone", "STUDY", nil, -1},
		{"an empty Study Instance UID", "STUDY", map[tag.Tag]string{study: ""}, -1},
		{"a wildcard", "STUDY", map[tag.Tag]string{study: "*"}, -1},
		{"a patient's name alone", "STUDY", map[tag.Tag]string{tag.New(0x0010, 0x0010): "SMITH^JOHN"}, -1},
		{"a series level without its key", "SERIES", map[tag.Tag]string{study: "1.2.1"}, -1},
		{"an image level without its key", "IMAGE", map[tag.Tag]string{study: "1.2.1", series: "1.2.1.1"}, -1},
		{"a study", "STUDY", map[tag.Tag]string{study: "1.2.1"}, 3},
		{"a series", "SERIES", map[tag.Tag]string{study: "1.2.1", series: "1.2.1.1"}, 2},
		{"an image", "IMAGE", map[tag.Tag]string{study: "1.2.1", series: "1.2.1.1", sop: "1.2.1.1.1"}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n, err := h.CountCMoveMatches(ctx, &network.CMoveRequest{
				AffectedSOPClass: network.StudyRootQueryRetrieveMove, DataSet: query(c.level, c.keys)})
			var hierarchy *matching.HierarchyError
			switch {
			case c.want < 0 && !errors.As(err, &hierarchy):
				t.Errorf("%d instances, %v; want refused A900", n, err)
			case c.want >= 0 && (err != nil || n != c.want):
				t.Errorf("%d instances, %v; want %d", n, err, c.want)
			}
		})
	}
}
