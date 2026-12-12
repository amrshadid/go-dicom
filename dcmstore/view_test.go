package dcmstore_test

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagQRView         = tag.New(0x0008, 0x0053)
	tagSOPInstanceKey = tag.New(0x0008, 0x0018)
	tagSeriesCount    = tag.New(0x0020, 0x1209)
)

const viewBase = "1.2.826.0.1.3680043.8.498.77"

// viewStore holds a Classic CT series of three slices and a presentation
// state of the same patient that refers to the second and third.
func viewStore(t *testing.T) (*dcmstore.Store, []*dataset.Dataset) {
	t.Helper()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	slices := testseries.Build(t, testseries.Spec{Modality: "CT", UIDBase: viewBase, Rows: 4, Columns: 4, Slices: 3,
		PixelSpacing: 0.5, Gap: 2})
	for _, ds := range slices {
		// Type 2 attributes the slices leave out, which a converted image
		// would lack in turn.
		testseries.Set(t, ds, tag.New(0x0008, 0x0090), dataelem.PN, "")
		testseries.Set(t, ds, tag.New(0x0020, 0x0060), dataelem.CS, "")
		testseries.Set(t, ds, tag.New(0x0020, 0x1040), dataelem.LO, "")
		if _, err := store.Store(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	}
	ps := dataset.NewDataset()
	set := func(ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, v any) { testseries.Set(t, ds, tg, vr, v) }
	set(ps, tagSOPClassKey, dataelem.UI, "1.2.840.10008.5.1.4.1.1.11.1")
	set(ps, tagSOPInstanceKey, dataelem.UI, viewBase+".9.1")
	set(ps, tag.New(0x0010, 0x0010), dataelem.PN, "Test^Series")
	set(ps, tag.New(0x0010, 0x0020), dataelem.LO, "TS-001")
	set(ps, tagStudyUID, dataelem.UI, viewBase+".2")
	set(ps, tagSeriesUIDKey, dataelem.UI, viewBase+".5")
	set(ps, tag.New(0x0008, 0x0060), dataelem.CS, "PR")
	images := sequence.New()
	for _, ds := range slices[1:] {
		item := dataset.NewDataset()
		set(item, tag.New(0x0008, 0x1150), dataelem.UI, testseries.CTImageStorage)
		set(item, tag.New(0x0008, 0x1155), dataelem.UI, ds.TextOrEmpty(tagSOPInstanceKey))
		_ = images.Append(item)
	}
	seriesItem := dataset.NewDataset()
	set(seriesItem, tagSeriesUIDKey, dataelem.UI, viewBase+".3")
	set(seriesItem, tag.New(0x0008, 0x1140), dataelem.SQ, images)
	set(ps, tag.New(0x0008, 0x1115), dataelem.SQ, sequence.NewFromItems(seriesItem))
	if _, err := store.Store(context.Background(), ps); err != nil {
		t.Fatal(err)
	}
	return store, slices
}

// find runs a Study Root C-FIND through the Handler with the keys given as
// tag, VR, value triples, on an association that agreed agreed.
func find(t *testing.T, store *dcmstore.Store, agreed network.QueryExtendedNegotiation, keys ...any) []*network.CFindResponse {
	t.Helper()
	identifier := dataset.NewDataset()
	for i := 0; i+2 < len(keys); i += 3 {
		testseries.Set(t, identifier, keys[i].(tag.Tag), keys[i+1].(dataelem.VR), keys[i+2])
	}
	responses, err := dcmstore.NewHandler(store).HandleCFind(context.Background(), &network.CFindRequest{
		AffectedSOPClass:    network.StudyRootQueryRetrieveFind,
		DataSet:             identifier,
		ExtendedNegotiation: agreed.Encode(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return responses
}

func text(r *network.CFindResponse, tg tag.Tag) string {
	if r.DataSet == nil {
		return ""
	}
	return strings.TrimRight(r.DataSet.TextOrEmpty(tg), "\x00 ")
}

// TestQueryRetrieveView: on an association that agreed Enhanced
// Multi-Frame Image Conversion, a C-FIND naming ENHANCED finds the Classic
// series as one Legacy Converted Enhanced CT image in a new series, and the
// presentation state that referred to it as a new instance in a new series
// (PS3.4 C.4.1.2.2.2, C.3.5); a C-GET in the view sends that image, a valid
// one; a CLASSIC view of it finds the slices again. Not agreed, the view is
// not applied; an unknown view is A900.
func TestQueryRetrieveView(t *testing.T) {
	store, slices := viewStore(t)
	agreed := network.QueryExtendedNegotiation{EnhancedConversion: true}
	series := func(negotiated network.QueryExtendedNegotiation, view string) map[string]string {
		got := map[string]string{}
		for _, r := range find(t, store, negotiated, tagQRLevel, dataelem.CS, "SERIES", tagStudyUID, dataelem.UI, viewBase+".2",
			tagSeriesUIDKey, dataelem.UI, "", tagSeriesCount, dataelem.IS, "", tagQRView, dataelem.CS, view) {
			if r.Status != network.StatusPending {
				t.Fatalf("status 0x%04X", r.Status)
			}
			if r.DataSet.Contains(tagQRView) {
				t.Errorf("the response holds Query/Retrieve View, which is not a key")
			}
			got[text(r, tagSeriesUIDKey)] = text(r, tagSeriesCount)
		}
		return got
	}
	if got := series(network.QueryExtendedNegotiation{}, "ENHANCED"); len(got) != 2 || got[viewBase+".3"] != "3" {
		t.Errorf("not agreed: series %v, want the stored ones", got)
	}
	enhanced := series(agreed, "ENHANCED")
	if len(enhanced) != 2 || enhanced[viewBase+".3"] != "" || enhanced[viewBase+".5"] != "" {
		t.Fatalf("ENHANCED: series %v, want two new ones", enhanced)
	}
	for uid, count := range enhanced {
		if count != "1" {
			t.Errorf("ENHANCED: series %s holds %s instances, want 1", uid, count)
		}
	}

	images := find(t, store, agreed, tagQRLevel, dataelem.CS, "IMAGE", tagQRView, dataelem.CS, "ENHANCED",
		tagSOPInstanceKey, dataelem.UI, "", tagSOPClassKey, dataelem.UI, "")
	var image string
	classes := map[string]bool{}
	for _, r := range images {
		classes[text(r, tagSOPClassKey)] = true
		if text(r, tagSOPClassKey) == multiframe.CT.LegacyConvertedSOPClass() {
			image = text(r, tagSOPInstanceKey)
		}
	}
	if len(images) != 2 || image == "" || !classes["1.2.840.10008.5.1.4.1.1.11.1"] {
		t.Fatalf("ENHANCED images: %v", classes)
	}

	// The view is the same each time, so the C-GET after the C-FIND names
	// the instance the C-FIND found.
	identifier := dataset.NewDataset()
	testseries.Set(t, identifier, tagQRLevel, dataelem.CS, "IMAGE")
	testseries.Set(t, identifier, tagSOPInstanceKey, dataelem.UI, image)
	testseries.Set(t, identifier, tagQRView, dataelem.CS, "ENHANCED")
	handler := dcmstore.NewHandler(store)
	retrieveAgreed := network.RetrieveExtendedNegotiation{EnhancedConversion: true}.Encode()
	response, err := handler.HandleCGet(context.Background(), &network.CGetRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveGet, DataSet: identifier, ExtendedNegotiation: retrieveAgreed,
	})
	if err != nil || len(response.Instances) != 1 {
		t.Fatalf("C-GET in the view: %v, %+v", err, response)
	}
	got := response.Instances[0]
	if got.TextOrEmpty(tagSOPClassKey) != multiframe.CT.LegacyConvertedSOPClass() || got.TextOrEmpty(tag.New(0x0028, 0x0008)) != "3" {
		t.Errorf("C-GET sent %s with %s frames", got.TextOrEmpty(tagSOPClassKey), got.TextOrEmpty(tag.New(0x0028, 0x0008)))
	}
	// The bytes path sends the same instance.
	plan, err := handler.PlanCGet(context.Background(), &network.CGetRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveGet, DataSet: identifier, ExtendedNegotiation: retrieveAgreed,
	})
	if err != nil || plan.Count != 1 || plan.Contexts[0].SOPClassUID != multiframe.CT.LegacyConvertedSOPClass() {
		t.Fatalf("PlanCGet: %v, %+v", err, plan)
	}
	out := make(chan network.RetrieveItem, 4)
	if err := handler.SendCGet(context.Background(), &network.CGetRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveGet, DataSet: identifier, ExtendedNegotiation: retrieveAgreed,
	}, out); err != nil {
		t.Fatal(err)
	}
	close(out)
	for item := range out {
		body, err := item.Open(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(body)
		if item.Request.SOPInstanceUID != image || len(b) == 0 {
			t.Errorf("SendCGet sent %s, %d bytes", item.Request.SOPInstanceUID, len(b))
		}
	}
	// Without the view the instance is not held.
	testseries.Set(t, identifier, tagQRView, dataelem.CS, "")
	if response, err := handler.HandleCGet(context.Background(), &network.CGetRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveGet, DataSet: identifier, ExtendedNegotiation: retrieveAgreed,
	}); err != nil || len(response.Instances) != 0 {
		t.Errorf("C-GET in the default view sent %d instances", len(response.Instances))
	}

	if r := find(t, store, agreed, tagQRLevel, dataelem.CS, "SERIES", tagQRView, dataelem.CS, "RIGHT"); len(r) != 1 ||
		r[0].Status != network.StatusQRIdentifierNotMatch {
		t.Errorf("an unknown view: %+v", r)
	}

	// The enhanced image, stored, is the slices again in the CLASSIC view.
	other, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	if _, err := other.Store(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	classic := find(t, other, agreed, tagQRLevel, dataelem.CS, "IMAGE", tagQRView, dataelem.CS, "CLASSIC",
		tagSOPInstanceKey, dataelem.UI, "", tagSOPClassKey, dataelem.UI, "")
	if len(classic) != len(slices) {
		t.Fatalf("CLASSIC: %d images, want %d", len(classic), len(slices))
	}
	for _, r := range classic {
		if text(r, tagSOPClassKey) != testseries.CTImageStorage {
			t.Errorf("CLASSIC: an image of %s", text(r, tagSOPClassKey))
		}
	}

	if _, ok := outsidetools.FindDciodvfy(); !ok {
		return
	}
	path := filepath.Join(t.TempDir(), "enhanced.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, got, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if result := outsidetools.Verify(t, path); len(result.Errors) > 0 {
		t.Errorf("dciodvfy finds errors in the image the view sent:\n%s", strings.Join(result.Errors, "\n"))
	}
}
