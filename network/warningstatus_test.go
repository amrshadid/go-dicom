package network

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// One rule for what a C-STORE, C-MOVE or C-GET returns, whatever the call:
// the error is nil exactly when the peer's status is Success or a Warning
// (PS3.7 Annex C), since a warning means the operation was performed (PS3.4
// B.2.3 for C-STORE, C.4.2.1.5 and C.4.3.1.4 for B000 on a retrieve). A
// Failure or Cancel status is a *DIMSEError carrying it. Any other error says
// no status was obtained.

// storeStatuses are the statuses a C-STORE peer answers in these tests: each
// class, and each storage warning of PS3.4 B.2.3.
var storeStatuses = []uint16{
	StatusSuccess, StatusWarning,
	StatusStorageCoercionOfDataElements, StatusStorageElementsDiscarded, StatusStorageDataSetNotMatchSOPClass,
	StatusOutOfResources, 0xA900, StatusUnableToProcess, StatusCancel,
}

// wantStored reports whether status is one the rule returns no error for.
func wantStored(status uint16) bool {
	c := CategorizeStatus(status)
	return c == StatusCategorySuccess || c == StatusCategoryWarning
}

// checkStatusError says what is wrong with err for a peer that answered
// status, or "" when err follows the rule.
func checkStatusError(status uint16, err error) string {
	if wantStored(status) {
		if err != nil {
			return "an error for a status that means the operation was performed: " + err.Error()
		}
		return ""
	}
	var dimse *DIMSEError
	if !errors.As(err, &dimse) {
		return "no *DIMSEError for a failure status"
	}
	if dimse.Status != status {
		return "the *DIMSEError carries another status"
	}
	if IsTransportError(err) {
		return "IsTransportError is true for a status the peer answered"
	}
	return ""
}

// TestStoreCallsAgreeOnEveryStatus: Store, StoreWithResponse, StoreStream and
// StoreStreamWithResponse return the same error class for each status, and
// those that return the status return the peer's.
func TestStoreCallsAgreeOnEveryStatus(t *testing.T) {
	for _, status := range storeStatuses {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, scu := streamServer(t, ctx, NetworkConfig{}, &sinkHandler{status: status})
		ds := makeInstance(CTImageStorageUID, "1.2.3.4", "Status^Test")
		ds.SetTransferSyntaxUID(ImplicitVRLittleEndianUID)

		if msg := checkStatusError(status, scu.Store(ctx, ds)); msg != "" {
			t.Errorf("0x%04X Store: %s", status, msg)
		}
		resp, err := scu.StoreWithResponse(ctx, ds)
		if msg := checkStatusError(status, err); msg != "" {
			t.Errorf("0x%04X StoreWithResponse: %s", status, msg)
		}
		if resp.Status != status {
			t.Errorf("0x%04X StoreWithResponse: status 0x%04X", status, resp.Status)
		}
		if resp.TransferSyntaxUID != ImplicitVRLittleEndianUID {
			t.Errorf("0x%04X StoreWithResponse: sent in %q", status, resp.TransferSyntaxUID)
		}

		request := func() StoreStreamRequest {
			return StoreStreamRequest{SOPClassUID: CTImageStorageUID, SOPInstanceUID: "1.2.3.4",
				TransferSyntaxUID: ImplicitVRLittleEndianUID, DataSet: &patternReader{n: 100}}
		}
		got, err := scu.StoreStream(ctx, request())
		if msg := checkStatusError(status, err); msg != "" {
			t.Errorf("0x%04X StoreStream: %s", status, msg)
		}
		if got != status {
			t.Errorf("0x%04X StoreStream: status 0x%04X", status, got)
		}
		streamResp, err := scu.StoreStreamWithResponse(ctx, request())
		if msg := checkStatusError(status, err); msg != "" {
			t.Errorf("0x%04X StoreStreamWithResponse: %s", status, msg)
		}
		if streamResp.Status != status || streamResp.TransferSyntaxUID != ImplicitVRLittleEndianUID {
			t.Errorf("0x%04X StoreStreamWithResponse: %+v", status, streamResp)
		}
		cancel()
	}
}

// TestNoStatusIsATransportError: a store that never reached the peer has no
// status, and IsTransportError says so.
func TestNoStatusIsATransportError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scu := NewSCU(SCUConfig{CallingAE: "SENDER", CalledAE: "NOBODY", Address: "127.0.0.1:1"})
	err := scu.Store(ctx, makeInstance(CTImageStorageUID, "1.2.3.4", "No^Peer"))
	if err == nil || !IsTransportError(err) {
		t.Errorf("Store without an association: %v, IsTransportError %v", err, IsTransportError(err))
	}
	resp, err := scu.StoreWithResponse(ctx, makeInstance(CTImageStorageUID, "1.2.3.4", "No^Peer"))
	if err == nil || !IsTransportError(err) || resp.Status != 0 {
		t.Errorf("StoreWithResponse without an association: %+v, %v", resp, err)
	}
	if IsTransportError(nil) {
		t.Error("IsTransportError(nil) is true")
	}
	if IsTransportError(NewDIMSEError("X", "a status", StatusUnableToProcess)) {
		t.Error("IsTransportError is true for a *DIMSEError")
	}
}

// TestMoveAndGetFollowTheRule: Move and Get return nil for Success and for
// B000 (some sub-operations failed), and a *DIMSEError with the status for a
// failure (A702, every sub-operation failed; a handler's A700 and A900) and
// for a cancel. MoveWithSOPClass, GetWithSOPClass and RetrieveResult.Err
// agree with them.
func TestMoveAndGetFollowTheRule(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	cases := []struct {
		name   string
		failed map[string]uint16 // instance -> the destination's status
		plan   error
		want   uint16
	}{
		{"success", nil, nil, StatusSuccess},
		{"one failed", map[string]uint16{"1.2.3.2": StatusOutOfResources}, nil, StatusGetWarningPartial},
		{"all failed", map[string]uint16{"1.2.3.1": StatusOutOfResources, "1.2.3.2": StatusOutOfResources,
			"1.2.3.3": StatusOutOfResources}, nil, StatusOutOfResourcesSubOperations},
		{"out of resources", nil, NewStatusError(StatusOutOfResources, "busy"), StatusOutOfResources},
		{"identifier", nil, NewStatusError(0xA900, "no such model"), 0xA900},
	}
	for _, c := range cases {
		d := &destination{status: c.failed}
		dest := startDestination(t, ctx, d)
		archive := &storedArchive{instances: twoClassStudy()[:3], planErr: c.plan}
		server := startModels(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
		scu := requestor(t, ctx, server.Addr(), bothModels(), nil)

		if msg := checkStatusError(c.want, scu.Move(ctx, dataset.NewDataset(), "DEST")); msg != "" {
			t.Errorf("%s: Move: %s", c.name, msg)
		}
		result, err := scu.MoveWithSOPClass(ctx, PatientRootQueryRetrieveMove, dataset.NewDataset(), "DEST",
			RetrieveOptions{})
		if err != nil || result.Status != c.want {
			t.Errorf("%s: MoveWithSOPClass: %+v, %v", c.name, result, err)
		} else if msg := checkStatusError(c.want, result.Err()); msg != "" {
			t.Errorf("%s: RetrieveResult.Err of a move: %s", c.name, msg)
		}

		// C-GET sends to the requestor, which here answers each instance
		// with the status the destination would have.
		getArchive := &storedArchive{instances: twoClassStudy()[:3], planErr: c.plan}
		getServer := startModels(t, ctx, getArchive, SCPConfig{})
		getter := streamRequestor(t, ctx, getServer.Addr(), c.failed)
		if msg := checkStatusError(c.want, getter.Get(ctx, dataset.NewDataset())); msg != "" {
			t.Errorf("%s: Get: %s", c.name, msg)
		}
		result, err = getter.GetWithSOPClass(ctx, PatientRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{})
		if err != nil || result.Status != c.want {
			t.Errorf("%s: GetWithSOPClass: %+v, %v", c.name, result, err)
		} else if msg := checkStatusError(c.want, result.Err()); msg != "" {
			t.Errorf("%s: RetrieveResult.Err of a get: %s", c.name, msg)
		}
	}
}

// streamRequestor associates with an archive proposing bothModels and the
// RLE CT context twoClassStudy needs, and answers each C-GET sub-operation
// with the status statuses gives its instance, success for any other.
func streamRequestor(t *testing.T, ctx context.Context, address string, statuses map[string]uint16) *SCU {
	t.Helper()
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: address,
		OnCStoreStream: func(_ context.Context, _, uid, _ string, data io.Reader) uint16 {
			if _, err := io.Copy(io.Discard, data); err != nil {
				return StatusUnableToProcess
			}
			if status, ok := statuses[uid]; ok {
				return status
			}
			return StatusSuccess
		}})
	contexts := append(bothModels(), PresentationContextItem{ID: 17, AbstractSyntax: CTImageStorageUID,
		TransferSyntaxes: []string{RLELosslessUID}})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = scu.Association().transport.Close() })
	return scu
}

// TestGetWarningIsNotAnError: a C-GET whose requestor refuses one of the
// instances ends with B000, which Get returns as nil, as Move does.
func TestGetWarningIsNotAnError(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	archive := &storedArchive{instances: twoClassStudy()[:3]}
	server := startModels(t, ctx, archive, SCPConfig{})
	scu := streamRequestor(t, ctx, server.Addr(), map[string]uint16{"1.2.3.2": StatusOutOfResources})
	result, err := scu.GetWithSOPClass(ctx, PatientRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{})
	if err != nil || result.Status != StatusGetWarningPartial || result.Failed != 1 {
		t.Fatalf("GetWithSOPClass: %+v, %v", result, err)
	}
	if err := scu.Get(ctx, dataset.NewDataset()); err != nil {
		t.Errorf("Get of a retrieval that ended B000: %v", err)
	}
}

// TestMoveCountsADestinationsWarningAsAWarning: a C-MOVE whose destination
// stores an instance with a warning counts it among the warnings, on the
// path that sends decoded data sets as on the one that sends stored bytes.
// It was counted as failed on the first, because Store returned an error for
// a warning.
func TestMoveCountsADestinationsWarningAsAWarning(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &destination{status: map[string]uint16{"1.2.3.2": StatusStorageCoercionOfDataElements}}
	dest := startDestination(t, ctx, d)

	stored := &storedArchive{instances: twoClassStudy()[:3]}
	decoded := &QueryRetrieveHandler{OnMoveInstances: func(context.Context, string, string, *dataset.Dataset) ([]*dataset.Dataset, error) {
		var out []*dataset.Dataset
		for _, uid := range []string{"1.2.3.1", "1.2.3.2", "1.2.3.3"} {
			ds := makeInstance(CTImageStorageUID, uid, "Warn^Test")
			ds.SetTransferSyntaxUID(ExplicitVRLittleEndianUID)
			out = append(out, ds)
		}
		return out, nil
	}}
	for name, handler := range map[string]Handler{"stored": stored, "decoded": decoded} {
		server := startModels(t, ctx, handler, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
		scu := requestor(t, ctx, server.Addr(), bothModels(), nil)
		result, err := scu.MoveWithSOPClass(ctx, StudyRootQueryRetrieveMove, dataset.NewDataset(), "DEST",
			RetrieveOptions{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.Completed != 2 || result.Warning != 1 || result.Failed != 0 {
			t.Errorf("%s: counts %+v, want 2 completed and 1 warning", name, result)
		}
	}
}
