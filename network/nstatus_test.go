package network

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Tests of the N-service responses an MPPS SCP needs: the SOP Instance UID
// the SCP assigns to an N-CREATE that names none (PS3.7 10.1.5), the status
// fields of PS3.7 C.4.2 (Error Comment, Error ID, Offending Element,
// Attribute Identifier List), and a handler's error answered 0110 or with the
// status a *StatusError chooses, not with the C-service status C000.

// mppsHandler assigns instance UIDs, refuses an N-SET to a completed step and
// one missing an attribute, and fails as the test says.
type mppsHandler struct {
	BaseHandler
	mu        sync.Mutex
	set       []string
	completed map[string]bool
	fail      error
}

const assignedUID = "1.2.826.0.1.3680043.8.498.777"

func (h *mppsHandler) HandleNCreate(_ context.Context, req *NCreateRequest) (*NCreateResponse, error) {
	if h.fail != nil {
		return nil, h.fail
	}
	uid := req.AffectedSOPInstance
	if uid == "" {
		uid = assignedUID
	}
	return &NCreateResponse{Status: StatusSuccess, AffectedSOPInstance: uid}, nil
}

func (h *mppsHandler) HandleNSet(_ context.Context, req *NSetRequest) (*NSetResponse, error) {
	if h.fail != nil {
		return nil, h.fail
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.set = append(h.set, req.RequestedSOPInstance)
	switch {
	case h.completed[req.RequestedSOPInstance]:
		return &NSetResponse{Status: StatusProcessingFailure, Detail: StatusDetail{
			ErrorID: 0xA710, ErrorComment: "Performed Procedure Step Object may no longer be updated"}}, nil
	case req.RequestedSOPInstance == "1.2.3.missing":
		return &NSetResponse{Status: StatusMissingAttribute, Detail: StatusDetail{
			AttributeIdentifiers: []tag.Tag{tag.New(0x0040, 0x0252)}}}, nil
	case req.RequestedSOPInstance == "1.2.3.offending":
		return &NSetResponse{Status: 0x0106, Detail: StatusDetail{
			OffendingElements: []tag.Tag{tag.New(0x0040, 0x0252), tag.New(0x0040, 0x0250)}}}, nil
	}
	return &NSetResponse{Status: StatusSuccess}, nil
}

func startMPPS(t *testing.T, ctx context.Context, h *mppsHandler) *SCU {
	t.Helper()
	server, err := StartServer(ctx, SCPConfig{AETitle: "MPPS_SCP", Port: 0, BindAddress: "127.0.0.1"}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	server.SetSupportedAbstractSyntaxes([]string{VerificationSOPClassUID, ModalityPerformedProcedureStepUID})
	scu := NewSCU(SCUConfig{CallingAE: "MODALITY", CalledAE: "MPPS_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, []PresentationContextItem{{ID: 1,
		AbstractSyntax: ModalityPerformedProcedureStepUID, TransferSyntaxes: DefaultTransferSyntaxes()}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = scu.Release(context.Background()) })
	return scu
}

// TestNCreateReturnsTheAssignedInstanceUID: an N-CREATE with no Affected SOP
// Instance UID is answered with the one the handler assigned, and an N-SET to
// it reaches that instance; one that names a UID is answered with it.
func TestNCreateReturnsTheAssignedInstanceUID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h := &mppsHandler{}
	scu := startMPPS(t, ctx, h)

	resp, err := scu.NCreate(ctx, ModalityPerformedProcedureStepUID, "", dataset.NewDataset())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != StatusSuccess || resp.AffectedSOPInstance != assignedUID {
		t.Fatalf("N-CREATE with no UID: %+v, want the assigned %s", resp, assignedUID)
	}
	if _, err := scu.NSet(ctx, ModalityPerformedProcedureStepUID, resp.AffectedSOPInstance, dataset.NewDataset()); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	got := append([]string(nil), h.set...)
	h.mu.Unlock()
	if len(got) != 1 || got[0] != assignedUID {
		t.Errorf("the N-SET reached %v, want %s", got, assignedUID)
	}

	resp, err = scu.NCreate(ctx, ModalityPerformedProcedureStepUID, "1.2.3.named", dataset.NewDataset())
	if err != nil || resp.AffectedSOPInstance != "1.2.3.named" {
		t.Errorf("N-CREATE naming its UID: %+v, %v", resp, err)
	}
}

// TestNResponsesCarryTheirStatusDetail: the fields a handler sets in Detail
// reach the requestor: 0110 with Error ID A710 and its comment for a step
// already completed, 0120 with the Attribute Identifier List, 0106 with the
// Offending Elements.
func TestNResponsesCarryTheirStatusDetail(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h := &mppsHandler{completed: map[string]bool{"1.2.3.done": true}}
	scu := startMPPS(t, ctx, h)

	resp, err := scu.NSet(ctx, ModalityPerformedProcedureStepUID, "1.2.3.done", dataset.NewDataset())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != StatusProcessingFailure || resp.Detail.ErrorID != 0xA710 ||
		resp.Detail.ErrorComment != "Performed Procedure Step Object may no longer be updated" {
		t.Errorf("N-SET to a completed step: %+v", resp)
	}

	resp, err = scu.NSet(ctx, ModalityPerformedProcedureStepUID, "1.2.3.missing", dataset.NewDataset())
	if err != nil {
		t.Fatal(err)
	}
	if want := []tag.Tag{tag.New(0x0040, 0x0252)}; resp.Status != StatusMissingAttribute ||
		!reflect.DeepEqual(resp.Detail.AttributeIdentifiers, want) {
		t.Errorf("N-SET missing an attribute: %+v", resp)
	}

	resp, err = scu.NSet(ctx, ModalityPerformedProcedureStepUID, "1.2.3.offending", dataset.NewDataset())
	if err != nil {
		t.Fatal(err)
	}
	if want := []tag.Tag{tag.New(0x0040, 0x0252), tag.New(0x0040, 0x0250)}; resp.Status != 0x0106 ||
		!reflect.DeepEqual(resp.Detail.OffendingElements, want) {
		t.Errorf("N-SET with invalid values: %+v", resp)
	}
}

// TestNServiceHandlerErrors: a plain error is answered 0110 Processing
// failure, not C000; a *StatusError with its own status and comment.
func TestNServiceHandlerErrors(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		status  uint16
		comment string
	}{
		{"plain", errors.New("the database is down"), StatusProcessingFailure, ""},
		{"StatusError", NewStatusError(0x0213, "resource limitation"), 0x0213, "resource limitation"},
		{"wrapped StatusError", errors.Join(errors.New("context"), NewStatusError(0x0112, "no such instance")),
			0x0112, "no such instance"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			scu := startMPPS(t, ctx, &mppsHandler{fail: c.err})
			created, err := scu.NCreate(ctx, ModalityPerformedProcedureStepUID, "1.2.3.4", dataset.NewDataset())
			if err != nil {
				t.Fatal(err)
			}
			set, err := scu.NSet(ctx, ModalityPerformedProcedureStepUID, "1.2.3.4", dataset.NewDataset())
			if err != nil {
				t.Fatal(err)
			}
			for name, got := range map[string]struct {
				status uint16
				d      StatusDetail
			}{"N-CREATE": {created.Status, created.Detail}, "N-SET": {set.Status, set.Detail}} {
				if got.status != c.status || got.d.ErrorComment != c.comment {
					t.Errorf("%s: 0x%04X %q, want 0x%04X %q", name, got.status, got.d.ErrorComment, c.status, c.comment)
				}
			}
		})
	}
}
