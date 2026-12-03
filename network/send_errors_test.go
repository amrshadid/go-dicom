package network_test

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// storeOnlyAs sends ds to an SCP that accepts Secondary Capture in syntax
// alone, and returns the error from the send.
func storeOnlyAs(t *testing.T, ds *dataset.Dataset, syntax string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "ONE_SYNTAX", Port: 0, BindAddress: "127.0.0.1",
	}, &network.StorageHandler{
		OnStore: func(context.Context, string, string, *dataset.Dataset) uint16 { return network.StatusSuccess },
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()
	server.SetSupportedAbstractSyntaxes([]string{"1.2.840.10008.5.1.4.1.1.7"})
	server.SetSupportedTransferSyntaxes([]string{syntax})

	scu := network.NewSCU(network.SCUConfig{CallingAE: "SEND_SCU", CalledAE: "ONE_SYNTAX", Address: server.Addr()})
	if err := scu.Associate(ctx, []network.PresentationContextItem{{
		ID: 1, AbstractSyntax: "1.2.840.10008.5.1.4.1.1.7", TransferSyntaxes: []string{syntax},
	}}); err != nil {
		t.Fatalf("associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()
	return scu.Store(ctx, ds)
}

// TestASendWithNoCoderIsErrNoEncoder: a native image sent where the peer
// takes only a syntax this library cannot write fails with an error that
// errors.Is matches to dataset.ErrNoEncoder, so a sender can tell it from a
// coding that failed. Before, the reason survived only as text.
func TestASendWithNoCoderIsErrNoEncoder(t *testing.T) {
	ds, _ := nativeGray(t)
	err := storeOnlyAs(t, ds, network.JPEG2000Part2MultiComponentLosslessUID)
	if err == nil {
		t.Fatal("a native image was sent as JPEG 2000 Part 2")
	}
	if !errors.Is(err, dataset.ErrNoEncoder) || errors.Is(err, network.ErrLossyNotAllowed) {
		t.Errorf("the refusal %q is not ErrNoEncoder alone", err)
	}
	var pdu *network.PDUError
	if !errors.As(err, &pdu) {
		t.Errorf("the refusal %q is no longer a *PDUError", err)
	}
}

// TestACoderFailureOnASendIsNeitherRefusal: when a coder exists but cannot
// code the image, here JPEG-LS and 32 bits allocated, the error is the
// coder's, not ErrNoEncoder or ErrLossyNotAllowed.
func TestACoderFailureOnASendIsNeitherRefusal(t *testing.T) {
	ds, _ := nativeGray(t)
	us := func(v uint16) []byte { b := make([]byte, 2); binary.LittleEndian.PutUint16(b, v); return b }
	for _, e := range []struct {
		tag   tag.Tag
		vr    dataelem.VR
		value []byte
	}{
		{tag.New(0x0028, 0x0100), dataelem.US, us(32)},
		{tag.New(0x0028, 0x0101), dataelem.US, us(32)},
		{tag.New(0x0028, 0x0102), dataelem.US, us(31)},
		{tag.New(0x7FE0, 0x0010), dataelem.OB, make([]byte, 16*16*4)},
	} {
		ds.Remove(e.tag)
		if err := ds.Add(dataelem.NewDataElement(e.tag, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	err := storeOnlyAs(t, ds, network.JPEGLSLosslessUID)
	if err == nil {
		t.Fatal("a 32-bit image was sent as JPEG-LS")
	}
	if errors.Is(err, dataset.ErrNoEncoder) || errors.Is(err, network.ErrLossyNotAllowed) {
		t.Errorf("a coder's failure %q is reported as a refusal", err)
	}
}
