package network_test

import (
	"context"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

const mppsInstance = "1.2.826.0.1.3680043.10.511.7.1"

// mppsDataSet is a data set carrying a Performed Procedure Step Status, or
// none when status is empty, and a Performed Procedure Step ID.
func mppsDataSet(status string) *dataset.Dataset {
	ds := dataset.NewDataset()
	if status != "" {
		if len(status)%2 == 1 {
			status += " "
		}
		_ = ds.Add(dataelem.NewDataElement(tagPPSStatus, dataelem.CS, []byte(status)))
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0x0253), dataelem.SH, []byte("STEP01")))
	return ds
}

func mppsCreate(t *testing.T, h *network.MPPSHandler, uid, status string) *network.NCreateResponse {
	t.Helper()
	rsp, err := h.HandleNCreate(context.Background(), &network.NCreateRequest{
		AffectedSOPClass:    network.ModalityPerformedProcedureStepUID,
		AffectedSOPInstance: uid,
		DataSet:             mppsDataSet(status),
	})
	if err != nil {
		t.Fatalf("N-CREATE: %v", err)
	}
	return rsp
}

func mppsSet(t *testing.T, h *network.MPPSHandler, uid string, ds *dataset.Dataset) *network.NSetResponse {
	t.Helper()
	rsp, err := h.HandleNSet(context.Background(), &network.NSetRequest{
		RequestedSOPClass:    network.ModalityPerformedProcedureStepUID,
		RequestedSOPInstance: uid,
		DataSet:              ds,
	})
	if err != nil {
		t.Fatalf("N-SET: %v", err)
	}
	return rsp
}

// TestMPPSCreateNeedsInProgress: a step is created IN PROGRESS and nothing
// else (PS3.4 F.7.2.1); a duplicate UID is 0111H.
func TestMPPSCreateNeedsInProgress(t *testing.T) {
	h := &network.MPPSHandler{}

	if rsp := mppsCreate(t, h, mppsInstance, ""); rsp.Status != network.StatusMissingAttribute {
		t.Errorf("no status: 0x%04X, want 0x0120", rsp.Status)
	}
	rsp := mppsCreate(t, h, mppsInstance, "COMPLETED")
	if rsp.Status != network.StatusInvalidAttributeValue {
		t.Errorf("created COMPLETED: 0x%04X, want 0x0106", rsp.Status)
	}
	if len(rsp.Detail.OffendingElements) != 1 || rsp.Detail.OffendingElements[0] != tagPPSStatus {
		t.Errorf("offending elements %v, want (0040,0252)", rsp.Detail.OffendingElements)
	}
	if rsp := mppsCreate(t, h, mppsInstance, "IN PROGRESS"); rsp.Status != network.StatusSuccess {
		t.Fatalf("created IN PROGRESS: 0x%04X, want success", rsp.Status)
	}
	if rsp := mppsCreate(t, h, mppsInstance, "IN PROGRESS"); rsp.Status != network.StatusDuplicateSOPInstance {
		t.Errorf("created twice: 0x%04X, want 0x0111", rsp.Status)
	}
	// No UID: the SCP assigns one and says which.
	if rsp := mppsCreate(t, h, "", "IN PROGRESS"); rsp.Status != network.StatusSuccess || rsp.AffectedSOPInstance == "" {
		t.Errorf("created without a UID: 0x%04X, UID %q; want success and an assigned UID",
			rsp.Status, rsp.AffectedSOPInstance)
	}
}

// TestMPPSSetStateMachine walks IN PROGRESS to COMPLETED and checks that
// nothing moves the step after.
func TestMPPSSetStateMachine(t *testing.T) {
	for _, final := range []string{"COMPLETED", "DISCONTINUED"} {
		t.Run(final, func(t *testing.T) {
			store := network.NewMPPSMemoryStore()
			h := &network.MPPSHandler{Store: store}

			if rsp := mppsSet(t, h, mppsInstance, mppsDataSet(final)); rsp.Status != network.StatusNoSuchSOPInstance {
				t.Errorf("N-SET before N-CREATE: 0x%04X, want 0x0112", rsp.Status)
			}
			mppsCreate(t, h, mppsInstance, "IN PROGRESS")

			if rsp := mppsSet(t, h, mppsInstance, mppsDataSet("SCHEDULED")); rsp.Status != network.StatusInvalidAttributeValue {
				t.Errorf("N-SET to SCHEDULED: 0x%04X, want 0x0106", rsp.Status)
			}
			// An update that stays IN PROGRESS.
			if rsp := mppsSet(t, h, mppsInstance, mppsDataSet("")); rsp.Status != network.StatusSuccess {
				t.Fatalf("N-SET IN PROGRESS: 0x%04X", rsp.Status)
			}
			if rsp := mppsSet(t, h, mppsInstance, mppsDataSet(final)); rsp.Status != network.StatusSuccess {
				t.Fatalf("N-SET %s: 0x%04X", final, rsp.Status)
			}
			inst, found, _ := store.FindMPPS(context.Background(), mppsInstance)
			if !found || string(inst.Status) != final {
				t.Fatalf("stored step %+v, want %s", inst, final)
			}

			for _, again := range []string{"IN PROGRESS", final, ""} {
				rsp := mppsSet(t, h, mppsInstance, mppsDataSet(again))
				if rsp.Status != network.StatusProcessingFailure || rsp.Detail.ErrorID != network.MPPSErrorIDNotUpdatable {
					t.Errorf("N-SET %q after %s: 0x%04X Error ID %04X, want 0x0110 with A710",
						again, final, rsp.Status, rsp.Detail.ErrorID)
				}
			}
			inst, _, _ = store.FindMPPS(context.Background(), mppsInstance)
			if string(inst.Status) != final {
				t.Errorf("a refused N-SET changed the step to %q", inst.Status)
			}
		})
	}
}

// TestMPPSCallbacksCanRefuse: a failure from OnCreate or OnSet is answered
// and nothing is stored.
func TestMPPSCallbacksCanRefuse(t *testing.T) {
	store := network.NewMPPSMemoryStore()
	refuse := true
	var setFrom *network.MPPSInstance
	h := &network.MPPSHandler{
		Store: store,
		OnCreate: func(_ context.Context, inst *network.MPPSInstance) uint16 {
			if refuse {
				return network.StatusResourceLimitation
			}
			return network.StatusSuccess
		},
		OnSet: func(_ context.Context, inst *network.MPPSInstance, _ *dataset.Dataset) uint16 {
			setFrom = inst
			return network.StatusProcessingFailure
		},
	}
	if rsp := mppsCreate(t, h, mppsInstance, "IN PROGRESS"); rsp.Status != network.StatusResourceLimitation {
		t.Errorf("refused N-CREATE: 0x%04X", rsp.Status)
	}
	if _, found, _ := store.FindMPPS(context.Background(), mppsInstance); found {
		t.Fatal("a step OnCreate refused was stored")
	}
	refuse = false
	mppsCreate(t, h, mppsInstance, "IN PROGRESS")
	if rsp := mppsSet(t, h, mppsInstance, mppsDataSet("COMPLETED")); rsp.Status != network.StatusProcessingFailure {
		t.Errorf("refused N-SET: 0x%04X", rsp.Status)
	}
	if setFrom == nil || setFrom.Status != network.MPPSCompleted {
		t.Errorf("OnSet saw %+v, want the step as it would be stored, COMPLETED", setFrom)
	}
	inst, _, _ := store.FindMPPS(context.Background(), mppsInstance)
	if inst.Status != network.MPPSInProgress {
		t.Errorf("a step OnSet refused is %q, want IN PROGRESS", inst.Status)
	}
}

// TestMPPSOverTheNetwork runs the handler behind a server and the SCU
// helpers against it, so the status detail is seen on the wire.
func TestMPPSOverTheNetwork(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "MPPS_SCP", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.ModalityPerformedProcedureStepUID},
	}, &network.MPPSHandler{})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()

	scu := network.NewSCU(network.SCUConfig{CallingAE: "MODALITY", CalledAE: "MPPS_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, network.ModalityPerformedProcedurePresentationContexts()); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	if _, err := scu.CreateMPPS(ctx, mppsInstance, mppsDataSet("COMPLETED")); err == nil {
		t.Error("CreateMPPS sent a step that was not IN PROGRESS")
	}
	created, err := scu.CreateMPPS(ctx, "", mppsDataSet("IN PROGRESS"))
	if err != nil || created.Status != network.StatusSuccess {
		t.Fatalf("CreateMPPS: %v, %+v", err, created)
	}
	uid := created.AffectedSOPInstance
	if uid == "" {
		t.Fatal("the SCP-assigned UID did not reach the SCU")
	}
	if rsp, err := scu.SetMPPS(ctx, uid, mppsDataSet("DISCONTINUED")); err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("SetMPPS DISCONTINUED: %v, %+v", err, rsp)
	}
	rsp, err := scu.SetMPPS(ctx, uid, mppsDataSet("COMPLETED"))
	if err != nil {
		t.Fatalf("SetMPPS after the end: %v", err)
	}
	if rsp.Status != network.StatusProcessingFailure || rsp.Detail.ErrorID != network.MPPSErrorIDNotUpdatable {
		t.Errorf("N-SET to a final step: 0x%04X Error ID %04X, want 0x0110 with A710", rsp.Status, rsp.Detail.ErrorID)
	}
	if rsp, err := scu.SetMPPS(ctx, "1.2.3.999", mppsDataSet("COMPLETED")); err != nil || rsp.Status != network.StatusNoSuchSOPInstance {
		t.Errorf("N-SET to an unknown step: %v, %+v; want 0x0112", err, rsp)
	}
}

// TestADefaultSCPServesMPPSForAnMPPSHandler: an SCP on its default abstract
// syntaxes accepts MPPS when its handler is an MPPSHandler, or embeds one,
// and not otherwise.
func TestADefaultSCPServesMPPSForAnMPPSHandler(t *testing.T) {
	type embedding struct{ network.MPPSHandler }
	for _, c := range []struct {
		name    string
		handler network.Handler
		serves  bool
	}{
		{"MPPSHandler", &network.MPPSHandler{}, true},
		{"embedded", &embedding{}, true},
		{"echo", &network.EchoHandler{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "MPPS_SCP", Port: 0, BindAddress: "127.0.0.1"},
				c.handler)
			if err != nil {
				t.Fatalf("StartServer: %v", err)
			}
			defer server.Stop()
			scu := network.NewSCU(network.SCUConfig{CallingAE: "MODALITY", CalledAE: "MPPS_SCP", Address: server.Addr()})
			contexts := append(network.ModalityPerformedProcedurePresentationContexts(),
				network.PresentationContextItem{ID: 99, AbstractSyntax: network.VerificationSOPClassUID,
					TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID}})
			if err := scu.Associate(ctx, contexts); err != nil {
				t.Fatalf("Associate: %v", err)
			}
			defer func() { _ = scu.Release(ctx) }()
			_, err = scu.CreateMPPS(ctx, "", mppsDataSet("IN PROGRESS"))
			if served := err == nil; served != c.serves {
				t.Errorf("served %v (%v), want %v", served, err, c.serves)
			}
		})
	}
}
