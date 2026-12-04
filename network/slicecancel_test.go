package network

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// blockingQuery is an OnFind or OnGet callback that blocks until its context
// is canceled, as a search over a large archive would, and says when it
// started and whether the cancel reached it.
type blockingQuery struct {
	started  chan struct{}
	observed chan struct{}
}

func newBlockingQuery() *blockingQuery {
	return &blockingQuery{started: make(chan struct{}), observed: make(chan struct{})}
}

func (b *blockingQuery) run(ctx context.Context, _ string, _ *dataset.Dataset) ([]*dataset.Dataset, error) {
	close(b.started)
	select {
	case <-ctx.Done():
		close(b.observed)
		return nil, ctx.Err()
	case <-time.After(15 * time.Second):
		ds := dataset.NewDataset()
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte("LATE")))
		return []*dataset.Dataset{ds}, nil
	}
}

func (b *blockingQuery) requireObserved(t *testing.T) {
	t.Helper()
	select {
	case <-b.observed:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler's context was not canceled, so a C-CANCEL cannot stop a slice handler's search")
	}
}

// TestSliceCFindHandlerObservesCancel: a C-CANCEL cancels the context of a
// handler that returns its matches as a slice, while it is still searching,
// and the requestor gets the Cancel status. Before, only a CFindStreamer saw
// a cancel; the slice handler searched to the end and every match was sent.
func TestSliceCFindHandlerObservesCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	query := newBlockingQuery()
	server, err := StartServer(ctx, SCPConfig{AETitle: "SLICE_SCP", Port: 0, BindAddress: "127.0.0.1"},
		&QueryRetrieveHandler{OnFind: query.run})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()

	scu := NewSCU(SCUConfig{CallingAE: "SLICE_SCU", CalledAE: "SLICE_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, nil); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	findCtx, stopFind := context.WithCancel(ctx)
	go func() {
		<-query.started
		stopFind()
	}()
	matches := 0
	result, err := scu.FindEach(findCtx, PatientRootQueryRetrieveFind, dataset.NewDataset(), FindOptions{},
		func(FindMatch) error { matches++; return nil })
	query.requireObserved(t)
	if !errors.Is(err, context.Canceled) && !IsCanceled(err) {
		t.Fatalf("FindEach returned %v, want the cancel", err)
	}
	if result != nil && result.Status != StatusQRCancelMatchingTerminated {
		t.Errorf("final status 0x%04X, want Cancel 0xFE00", result.Status)
	}
	if matches != 0 {
		t.Errorf("%d matches arrived after the cancel", matches)
	}

	// The association is still usable: the watcher gave the reader back.
	if err := scu.Echo(ctx); err != nil {
		t.Fatalf("C-ECHO after the canceled C-FIND: %v", err)
	}
}

// TestSliceCGetHandlerObservesCancel: a C-CANCEL that arrives while a slice
// C-GET handler is still finding the instances cancels its context, and the
// requestor gets the Cancel status with no sub-operations. Before, the
// handler ran under a context no cancel touched.
func TestSliceCGetHandlerObservesCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	query := newBlockingQuery()
	server, err := StartServer(ctx, SCPConfig{AETitle: "SLICE_SCP", Port: 0, BindAddress: "127.0.0.1"},
		&QueryRetrieveHandler{OnGet: query.run})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()

	var stored atomic.Int32
	scu := NewSCU(SCUConfig{
		CallingAE: "SLICE_SCU", CalledAE: "SLICE_SCP", Address: server.Addr(),
		OnCStore: func(context.Context, string, string, *dataset.Dataset) uint16 {
			stored.Add(1)
			return StatusSuccess
		},
	})
	if err := scu.Associate(ctx, []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: VerificationSOPClassUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	messageID := scu.PeekNextMessageID()
	go func() {
		<-query.started
		_ = scu.Cancel(ctx, messageID)
	}()
	q := dataset.NewDataset()
	_ = q.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0052), dataelem.CS, []byte("STUDY ")))
	err = scu.Get(ctx, q)
	query.requireObserved(t)
	if !IsCanceled(err) {
		t.Fatalf("Get returned %v, want the Cancel status", err)
	}
	if n := stored.Load(); n != 0 {
		t.Errorf("%d instances were stored after the cancel", n)
	}

	if err := scu.Echo(ctx); err != nil {
		t.Fatalf("C-ECHO after the canceled C-GET: %v", err)
	}
}
