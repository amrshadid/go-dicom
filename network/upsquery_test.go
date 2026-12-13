package network_test

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// jsonDataset reads a data set from the DICOM JSON model.
func jsonDataset(t *testing.T, s string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	if err := ds.FromDICOMJSONString(s); err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
	return ds
}

const (
	upsStepA = "1.2.826.0.1.3680043.10.511.6.1"
	upsStepB = "1.2.826.0.1.3680043.10.511.6.2"
	upsStepC = "1.2.826.0.1.3680043.10.511.6.3"
	upsTx    = "1.2.826.0.1.3680043.10.511.6.99"
)

// upsStepJSON is a scheduled step's attributes: its start, and a Scheduled
// Workitem Code Sequence of one code.
func upsStepJSON(start, code string) string {
	return `{
	"00741000": {"vr": "CS", "Value": ["SCHEDULED"]},
	"00404005": {"vr": "DT", "Value": ["` + start + `"]},
	"00741200": {"vr": "CS", "Value": ["MEDIUM"]},
	"00404018": {"vr": "SQ", "Value": [{
		"00080100": {"vr": "SH", "Value": ["` + code + `"]},
		"00080102": {"vr": "SH", "Value": ["DCM"]},
		"00080104": {"vr": "LO", "Value": ["Some work"]}
	}]},
	"00081195": {"vr": "UI"}
}`
}

// threeSteps is a UPS service over a memory store holding three steps:
// A (Dec 2, code 110005) and B (Dec 3, code 110005) scheduled, C (Nov 30,
// code 110005) scheduled; then B is claimed with upsTx.
func threeSteps(t *testing.T) *network.UPSService {
	t.Helper()
	store := network.NewUPSMemoryStore()
	svc := &network.UPSService{Store: store}
	ctx := context.Background()
	for uid, start := range map[string]string{
		upsStepA: "20261202090000", upsStepB: "20261203090000", upsStepC: "20261130090000",
	} {
		if status, err := svc.Create(ctx, uid, jsonDataset(t, upsStepJSON(start, "110005"))); err != nil || status != network.StatusSuccess {
			t.Fatalf("create %s: 0x%04X, %v", uid, status, err)
		}
	}
	if status, err := svc.ChangeState(ctx, upsStepB, upsTx, network.UPSInProgress); err != nil || status != network.StatusSuccess {
		t.Fatalf("claim: 0x%04X, %v", status, err)
	}
	return svc
}

// search returns the SOP Instance UIDs of the answers, sorted, and the answers.
func search(t *testing.T, svc *network.UPSService, query *dataset.Dataset) ([]string, []*dataset.Dataset) {
	t.Helper()
	var uids []string
	var answers []*dataset.Dataset
	status, err := svc.Search(context.Background(), query, func(ds *dataset.Dataset) bool {
		uid, _ := ds.GetTextValue(tag.New(0x0008, 0x0018))
		uids = append(uids, uid)
		answers = append(answers, ds)
		return true
	})
	if err != nil || status != network.StatusSuccess {
		t.Fatalf("search: 0x%04X, %v", status, err)
	}
	sort.Strings(uids)
	return uids, answers
}

// TestUPSSearchMatchesStateDateAndCode: a worklist query on Procedure Step
// State, a start range and a Scheduled Workitem Code Sequence item finds the
// steps that match all three, by their state now; the answers hold the keys
// asked for, the SOP Instance UID included, and never the Transaction UID.
func TestUPSSearchMatchesStateDateAndCode(t *testing.T) {
	svc := threeSteps(t)
	query := jsonDataset(t, `{
	"00741000": {"vr": "CS", "Value": ["SCHEDULED"]},
	"00404005": {"vr": "DT", "Value": ["20261201-"]},
	"00404018": {"vr": "SQ", "Value": [{"00080100": {"vr": "SH", "Value": ["110005"]}}]},
	"00080018": {"vr": "UI"},
	"00081195": {"vr": "UI"},
	"00741200": {"vr": "CS"}
}`)
	uids, answers := search(t, svc, query)
	if len(uids) != 1 || uids[0] != upsStepA {
		t.Fatalf("matched %v, want only %s (B is IN PROGRESS, C starts before)", uids, upsStepA)
	}
	answer := answers[0]
	if _, ok := answer.Get(tag.New(0x0008, 0x1195)); ok {
		t.Error("the answer holds the Transaction UID")
	}
	if v, _ := answer.GetTextValue(tag.New(0x0074, 0x1200)); v != "MEDIUM" {
		t.Errorf("Scheduled Procedure Step Priority %q", v)
	}

	// IN PROGRESS finds B, by the state it is in now, and not its Transaction UID.
	query = jsonDataset(t, `{"00741000": {"vr": "CS", "Value": ["IN PROGRESS"]}, "00081195": {"vr": "UI", "Value": ["`+upsTx+`"]}, "00080018": {"vr": "UI"}}`)
	if uids, answers := search(t, svc, query); len(uids) != 1 || uids[0] != upsStepB {
		t.Errorf("IN PROGRESS matched %v", uids)
	} else if _, ok := answers[0].Get(tag.New(0x0008, 0x1195)); ok {
		t.Error("the answer holds the Transaction UID")
	}

	// Universal matching on the SOP Instance UID: all three.
	if uids, _ := search(t, svc, jsonDataset(t, `{"00080018": {"vr": "UI"}}`)); len(uids) != 3 {
		t.Errorf("universal matching found %v", uids)
	}
	// By SOP Instance UID.
	if uids, _ := search(t, svc, jsonDataset(t, `{"00080018": {"vr": "UI", "Value": ["`+upsStepC+`"]}}`)); len(uids) != 1 || uids[0] != upsStepC {
		t.Errorf("by SOP Instance UID: %v", uids)
	}
}

// TestUPSSearchWithNoKeysFindsNothing: an Identifier with no keys has no
// matches (PS3.4 CC.2.8.3.1), and the Transaction UID is no key.
func TestUPSSearchWithNoKeysFindsNothing(t *testing.T) {
	svc := threeSteps(t)
	for _, q := range []string{`{}`, `{"00081195": {"vr": "UI"}}`, `{"00080005": {"vr": "CS", "Value": ["ISO_IR 192"]}}`} {
		if uids, _ := search(t, svc, jsonDataset(t, q)); len(uids) != 0 {
			t.Errorf("%s matched %v", q, uids)
		}
	}
}

// opaqueUPSStore is a UPSStore that can neither list nor match its steps.
type opaqueUPSStore struct{ network.UPSStore }

// TestUPSSearchOfAStoreThatCannotSearch: C000 with a comment saying why.
func TestUPSSearchOfAStoreThatCannotSearch(t *testing.T) {
	svc := &network.UPSService{Store: opaqueUPSStore{network.NewUPSMemoryStore()}}
	_, err := svc.Search(context.Background(), jsonDataset(t, `{"00080018": {"vr": "UI"}}`),
		func(*dataset.Dataset) bool { return true })
	var se *network.StatusError
	if !errors.As(err, &se) || se.Status != network.StatusUnableToProcess || se.Comment == "" {
		t.Errorf("%v", err)
	}
}

// TestUPSSearchStopsWhenTold: fn returning false ends the search with
// Success.
func TestUPSSearchStopsWhenTold(t *testing.T) {
	svc := threeSteps(t)
	n := 0
	status, err := svc.Search(context.Background(), jsonDataset(t, `{"00080018": {"vr": "UI"}}`),
		func(*dataset.Dataset) bool { n++; return false })
	if err != nil || status != network.StatusSuccess || n != 1 {
		t.Errorf("0x%04X, %v, %d answers", status, err, n)
	}
}

// TestUPSCFindOverDIMSE: a C-FIND on UPS Pull, Watch and Query, to a
// UPSHandler over the memory store, gets the matches; a C-FIND on another
// model is not answered by it.
func TestUPSCFindOverDIMSE(t *testing.T) {
	svc := threeSteps(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "UPS_SCP", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.UnifiedProcedureStepPushUID, network.UnifiedProcedureStepPullUID,
			network.UnifiedProcedureStepWatchUID, network.UnifiedProcedureStepQueryUID, network.StudyRootQueryRetrieveFind}},
		&network.UPSHandler{Service: svc})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	scu := network.NewSCU(network.SCUConfig{CallingAE: "UPS_SCU", CalledAE: "UPS_SCP", Address: server.Addr()})
	contexts := append(network.UnifiedProcedureStepPresentationContexts(), network.QueryRetrievePresentationContexts()...)
	for i := range contexts {
		contexts[i].ID = byte(2*i + 1)
	}
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()

	query := `{
	"00741000": {"vr": "CS", "Value": ["SCHEDULED"]},
	"00404005": {"vr": "DT", "Value": ["20261201-"]},
	"00404018": {"vr": "SQ", "Value": [{"00080100": {"vr": "SH", "Value": ["110005"]}}]},
	"00080018": {"vr": "UI"},
	"00081195": {"vr": "UI"}
}`
	for _, class := range []string{network.UnifiedProcedureStepPullUID, network.UnifiedProcedureStepWatchUID,
		network.UnifiedProcedureStepQueryUID} {
		var uids []string
		result, err := scu.FindEach(ctx, class, jsonDataset(t, query), network.FindOptions{}, func(m network.FindMatch) error {
			uid, _ := m.DataSet.GetTextValue(tag.New(0x0008, 0x0018))
			uids = append(uids, uid)
			if _, ok := m.DataSet.Get(tag.New(0x0008, 0x1195)); ok {
				t.Error("a match holds the Transaction UID")
			}
			return nil
		})
		if err != nil || result.Status != network.StatusSuccess {
			t.Fatalf("%s: %+v, %v", class, result, err)
		}
		if len(uids) != 1 || uids[0] != upsStepA {
			t.Errorf("%s: matched %v", class, uids)
		}
	}

	result, err := scu.FindEach(ctx, network.StudyRootQueryRetrieveFind,
		jsonDataset(t, `{"00080052": {"vr": "CS", "Value": ["STUDY"]}, "0020000D": {"vr": "UI"}}`),
		network.FindOptions{}, func(network.FindMatch) error { return nil })
	if err != nil || result == nil || network.IsSuccess(result.Status) {
		t.Errorf("a Study Root C-FIND to a UPS handler: %+v, %v", result, err)
	}
}

// blockingUPSStore lists one step, then waits for its context to end.
type blockingUPSStore struct {
	*network.UPSMemoryStore
	listing chan struct{}
}

func (s *blockingUPSStore) EachUPS(ctx context.Context, fn func(*network.UPSStep) bool) error {
	close(s.listing)
	<-ctx.Done()
	return ctx.Err()
}

// TestUPSCFindCanceled: a C-CANCEL while the store is being searched ends
// the C-FIND with Cancel (FE00).
func TestUPSCFindCanceled(t *testing.T) {
	store := &blockingUPSStore{UPSMemoryStore: network.NewUPSMemoryStore(), listing: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "UPS_SCP", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.UnifiedProcedureStepPullUID}},
		&network.UPSHandler{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	scu := network.NewSCU(network.SCUConfig{CallingAE: "UPS_SCU", CalledAE: "UPS_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, network.UnifiedProcedureStepPresentationContexts()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()

	result, err := scu.FindEach(ctx, network.UnifiedProcedureStepPullUID, jsonDataset(t, `{"00080018": {"vr": "UI"}}`),
		network.FindOptions{OnStart: func(id uint16) {
			go func() {
				<-store.listing
				_ = scu.Cancel(ctx, id)
			}()
		}}, func(network.FindMatch) error { return nil })
	if err != nil || result == nil || result.Status != network.StatusCancel {
		t.Errorf("%+v, %v", result, err)
	}
}
