package network

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestABaseHandlerDoesNotClaimToStore: an SCP whose handler leaves C-STORE
// to BaseHandler, as an echo-only server does, refuses an instance rather
// than answering Success for something it kept nowhere. Every storage class
// is accepted by default, so before this a modality sending to such a server
// was told its instances were stored.
func TestABaseHandlerDoesNotClaimToStore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	server, err := StartServer(ctx, SCPConfig{AETitle: "BASE_SCP", Port: 0, BindAddress: "127.0.0.1"}, &EchoHandler{})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()

	scu := NewSCU(SCUConfig{CallingAE: "BASE_SCU", CalledAE: "BASE_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, []PresentationContextItem{{ID: 1, AbstractSyntax: CTImageStorageUID,
		TransferSyntaxes: []string{ExplicitVRLittleEndianUID}}}); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte(CTImageStorageUID+"\x00")))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.260.2\x00")))
	err = scu.Store(ctx, ds)
	var status *DIMSEError
	if !errors.As(err, &status) || status.Status != StatusUnableToProcess {
		t.Fatalf("Store returned %v, want a refusal with status 0x%04X", err, StatusUnableToProcess)
	}
}
