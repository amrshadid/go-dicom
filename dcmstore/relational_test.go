package dcmstore_test

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagSeriesUIDKey = tag.New(0x0020, 0x000E)
	tagModalityKey  = tag.New(0x0008, 0x0060)
	tagSOPUIDKey    = tag.New(0x0008, 0x0018)
)

// cfind sends one C-FIND to a Handler over store and returns the responses.
func cfind(t *testing.T, store *dcmstore.Store, sopClass string, agreed network.QueryExtendedNegotiation,
	identifier *dataset.Dataset) []*network.CFindResponse {
	t.Helper()
	responses, err := dcmstore.NewHandler(store).HandleCFind(context.Background(), &network.CFindRequest{
		AffectedSOPClass: sopClass, DataSet: identifier, ExtendedNegotiation: agreed.Encode(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return responses
}

func identifierOf(level string, keys ...dataelem.DataElement) *dataset.Dataset {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0005), dataelem.CS, "ISO_IR 192"))
	_ = ds.Add(dataelem.NewDataElement(tagQRLevel, dataelem.CS, level))
	for i := range keys {
		_ = ds.Add(&keys[i])
	}
	return ds
}

func key(t tag.Tag, vr dataelem.VR, value string) dataelem.DataElement {
	return *dataelem.NewDataElement(t, vr, value)
}

func uidsOf(t *testing.T, responses []*network.CFindResponse, at tag.Tag) []string {
	t.Helper()
	var out []string
	for _, r := range responses {
		if r.Status != network.StatusPending {
			t.Fatalf("status 0x%04X", r.Status)
		}
		elem, _ := r.DataSet.Get(at)
		out = append(out, valueOf(elem))
	}
	sort.Strings(out)
	return out
}

// TestRelationalSeriesQuery: a SERIES query on Study Root with only
// PatientName=DOE* and no Study Instance UID finds every series of DOE's
// studies, with relational queries agreed (PS3.4 C.4.1.2.2.1) and, as the
// store has always answered it, without.
func TestRelationalSeriesQuery(t *testing.T) {
	store := negotiatedStore(t)
	identifier := identifierOf("SERIES", key(tagPatientNameKey, dataelem.PN, "DOE*"),
		key(tagSeriesUIDKey, dataelem.UI, ""))
	for name, agreed := range map[string]network.QueryExtendedNegotiation{
		"relational": {RelationalQueries: true}, "not agreed": {},
	} {
		got := strings.Join(uidsOf(t, cfind(t, store, network.StudyRootQueryRetrieveFind, agreed, identifier),
			tagSeriesUIDKey), ",")
		if got != "1.9.2.1,1.9.2.2" {
			t.Errorf("%s: found series %q, want 1.9.2.1,1.9.2.2", name, got)
		}
	}
}

// TestALevelTheModelLacksIsRefused: a PATIENT query on Study Root is A900,
// where the store answered it before; on Patient Root it is answered. A
// SERIES query on Patient/Study Only is A900 too.
func TestALevelTheModelLacksIsRefused(t *testing.T) {
	store := negotiatedStore(t)
	patient := identifierOf("PATIENT", key(tagPatientNameKey, dataelem.PN, "DOE*"),
		key(tag.New(0x0010, 0x0020), dataelem.LO, ""))
	for _, c := range []struct {
		class  string
		level  *dataset.Dataset
		status uint16
	}{
		{network.StudyRootQueryRetrieveFind, patient, network.StatusQRIdentifierNotMatch},
		{network.PatientRootQueryRetrieveFind, patient, network.StatusPending},
		{network.PatientStudyOnlyQueryRetrieveFind, identifierOf("SERIES"), network.StatusQRIdentifierNotMatch},
	} {
		responses := cfind(t, store, c.class, network.QueryExtendedNegotiation{}, c.level)
		if len(responses) == 0 || responses[0].Status != c.status {
			t.Errorf("%s: got %d responses, first %v; want status 0x%04X", c.class, len(responses), responses, c.status)
		}
	}
	// Store.Query checks no model, as before.
	if _, err := store.Query(context.Background(), patient); err != nil {
		t.Errorf("Store.Query refused a PATIENT query: %v", err)
	}
}

// TestKeysBelowTheLevel: Modality in a STUDY query is matched, a study
// matching when any of its series does; under relational queries it is
// answered with no value, since a study has many, and without them from one
// instance, as before.
func TestKeysBelowTheLevel(t *testing.T) {
	store := negotiatedStore(t)
	identifier := identifierOf("STUDY", key(tagStudyUID, dataelem.UI, ""), key(tagModalityKey, dataelem.CS, "PT"))
	for name, c := range map[string]struct {
		agreed   network.QueryExtendedNegotiation
		modality string
	}{
		"relational": {network.QueryExtendedNegotiation{RelationalQueries: true}, ""},
		"not agreed": {network.QueryExtendedNegotiation{}, "PT"},
	} {
		responses := cfind(t, store, network.StudyRootQueryRetrieveFind, c.agreed, identifier)
		if got := strings.Join(uidsOf(t, responses, tagStudyUID), ","); got != "1.9.2" {
			t.Fatalf("%s: found %q, want the study with a PT series", name, got)
		}
		elem, ok := responses[0].DataSet.Get(tagModalityKey)
		if !ok || valueOf(elem) != c.modality {
			t.Errorf("%s: Modality answered %q (%v), want %q", name, valueOf(elem), ok, c.modality)
		}
	}
}

// TestRelationalRetrieval: SOP Instance UID alone, at IMAGE level, names one
// instance to retrieve (PS3.4 C.4.2.2.2.1).
func TestRelationalRetrieval(t *testing.T) {
	store := negotiatedStore(t)
	matched, err := store.MatchingInstances(context.Background(),
		identifierOf("IMAGE", key(tagSOPUIDKey, dataelem.UI, "1.9.2.2.1")))
	if err != nil {
		t.Fatal(err)
	}
	if len(matched) != 1 || matched[0].SOPInstanceUID != "1.9.2.2.1" {
		t.Errorf("matched %v, want the one instance", matched)
	}
}

// TestARetrievalAtALevelTheModelLacksIsRefused: a C-MOVE or C-GET at a level
// the model of its SOP class does not have, PATIENT on Study Root, is A900,
// on every path a handler is called by; on Patient Root it retrieves.
func TestARetrievalAtALevelTheModelLacksIsRefused(t *testing.T) {
	store := negotiatedStore(t)
	h := dcmstore.NewHandler(store)
	ctx := context.Background()
	patient := identifierOf("PATIENT", key(tag.New(0x0010, 0x0020), dataelem.LO, "ID-1.9.2"))
	isA900 := func(err error) bool {
		var he *matching.HierarchyError
		return errors.As(err, &he)
	}

	get := &network.CGetRequest{AffectedSOPClass: network.StudyRootQueryRetrieveGet, DataSet: patient}
	if r, err := h.HandleCGet(ctx, get); err != nil || r.Status != network.StatusQRIdentifierNotMatch {
		t.Errorf("HandleCGet: %+v, %v; want A900", r, err)
	}
	if _, err := h.CountCGetMatches(ctx, get); !isA900(err) {
		t.Errorf("CountCGetMatches: %v, want A900", err)
	}
	if err := h.StreamCGet(ctx, get, make(chan *dataset.Dataset, 8)); !isA900(err) {
		t.Errorf("StreamCGet: %v, want A900", err)
	}
	move := &network.CMoveRequest{AffectedSOPClass: network.StudyRootQueryRetrieveMove, DataSet: patient}
	if r, err := h.HandleCMove(ctx, move); err != nil || r.Status != network.StatusQRIdentifierNotMatch {
		t.Errorf("HandleCMove: %+v, %v; want A900", r, err)
	}
	if _, err := h.CountCMoveMatches(ctx, move); !isA900(err) {
		t.Errorf("CountCMoveMatches: %v, want A900", err)
	}
	if err := h.StreamCMove(ctx, move, make(chan *dataset.Dataset, 8)); !isA900(err) {
		t.Errorf("StreamCMove: %v, want A900", err)
	}

	move.AffectedSOPClass = network.PatientRootQueryRetrieveMove
	if n, err := h.CountCMoveMatches(ctx, move); err != nil || n != 2 {
		t.Errorf("a PATIENT move on Patient Root: %d, %v; want DOE's 2 instances", n, err)
	}
}
