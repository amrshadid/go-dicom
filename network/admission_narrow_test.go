package network

import (
	"context"
	"sync/atomic"
	"testing"
)

// finds counts the C-FINDs a handler was asked.
type finds struct {
	BaseHandler
	n atomic.Int32
}

func (f *finds) HandleCFind(context.Context, *CFindRequest) ([]*CFindResponse, error) {
	f.n.Add(1)
	return nil, nil
}

func proposed() []PresentationContextItem {
	var out []PresentationContextItem
	for i, uid := range []string{PatientRootQueryRetrieveFind, PatientRootQueryRetrieveMove, CTImageStorageUID, VerificationSOPClassUID} {
		out = append(out, PresentationContextItem{ID: byte(2*i + 1), AbstractSyntax: uid,
			TransferSyntaxes: []string{ExplicitVRLittleEndianUID}})
	}
	return out
}

// TestAdmissionNarrowsTheAbstractSyntaxesPerCaller: a caller the function
// narrows to storage is given its storage and verification contexts and has
// the Query/Retrieve ones rejected with result 3, abstract syntax not
// supported (PS3.8 9.3.3.2); another caller, for whom it answers nil, is given
// them all. A C-FIND the first sends anyway, on the context it was refused, is
// not served; the association is ended, and the handler is not asked.
func TestAdmissionNarrowsTheAbstractSyntaxesPerCaller(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	handler := &finds{}
	var asked atomic.Int32
	server, err := StartServer(ctx, SCPConfig{
		AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: append(StorageAndVerificationSyntaxes(), PatientRootQueryRetrieveFind, PatientRootQueryRetrieveMove),
		NarrowAbstractSyntaxes: func(_ context.Context, req *AssociationRequest) []string {
			asked.Add(1)
			if req.CallingAE == "STORE_ONLY" {
				// Names a class the SCP does not support too, which does not
				// widen anything.
				return append(StorageAndVerificationSyntaxes(), "1.2.3.4.5.6.7")
			}
			return nil
		},
	}, handler)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	storeOnly := NewSCU(SCUConfig{CallingAE: "STORE_ONLY", CalledAE: "ARCHIVE", Address: server.Addr()})
	if err := storeOnly.Associate(ctx, proposed()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storeOnly.Association().transport.Close() }()
	accepted, refused := storeOnly.Association().AcceptedContexts(), storeOnly.Association().RefusedContexts()
	if len(accepted) != 2 || accepted[5] == nil || accepted[7] == nil {
		t.Errorf("accepted %v, want the storage and verification contexts, 5 and 7", accepted)
	}
	for _, id := range []byte{1, 3} {
		if refused[id] == nil || refused[id].Result != PCResultAbstractSyntaxNotSupported {
			t.Errorf("context %d: refused %+v, want result 3, abstract syntax not supported", id, refused[id])
		}
	}
	if why := storeOnly.Association().ExplainNoContextFor(PatientRootQueryRetrieveFind); why == "" {
		t.Error("the refusal of the C-FIND context is not explained")
	}
	if err := storeOnly.Echo(ctx); err != nil {
		t.Errorf("a C-ECHO on the accepted context: %v", err)
	}

	// A C-FIND on the context it was refused.
	assoc := storeOnly.Association()
	command, _ := EncodeCommandDataset(BuildCFindRQ(9, PatientRootQueryRetrieveFind, PriorityMedium))
	if err := assoc.SendPData(ctx, 1, command, true); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := assoc.ReceivePData(ctx); err == nil {
		t.Error("a C-FIND on a context that was rejected was answered")
	}
	if handler.n.Load() != 0 {
		t.Errorf("the handler was asked for %d C-FINDs on a rejected context", handler.n.Load())
	}

	// Another caller, not narrowed, has them all.
	other := NewSCU(SCUConfig{CallingAE: "ANOTHER", CalledAE: "ARCHIVE", Address: server.Addr()})
	if err := other.Associate(ctx, proposed()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Association().transport.Close() }()
	if got := other.Association().AcceptedContexts(); len(got) != 4 {
		t.Errorf("an unnarrowed caller was accepted %d contexts, want 4", len(got))
	}
	if asked.Load() != 2 {
		t.Errorf("the function was asked %d times, want once for each caller", asked.Load())
	}
}

// TestNarrowingThatPanicsRefusesTheCaller: a function that panics has decided
// nothing, and the caller is refused as with Admit.
func TestNarrowingThatPanicsRefusesTheCaller(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	server, err := StartServer(ctx, SCPConfig{
		AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		NarrowAbstractSyntaxes: func(context.Context, *AssociationRequest) []string { panic("boom") },
	}, &finds{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	scu := NewSCU(SCUConfig{CallingAE: "CALLER", CalledAE: "ARCHIVE", Address: server.Addr()})
	if err := scu.Associate(ctx, proposed()); err == nil {
		_ = scu.Association().transport.Close()
		t.Error("a caller was admitted by a function that panicked")
	}
}
