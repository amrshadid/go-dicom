package network_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
)

// TestNServiceRequestsReportADatasetThatCannotBeEncoded: NEventReport,
// NSet, NAction and NCreate threw away the error from encoding their data
// set and sent an empty one, so a data set the negotiated syntax cannot carry
// went out as nothing and the caller saw only what the peer made of that.
// Here the only syntax accepted is JPEG XL and the data set holds native
// pixels, which this library cannot code as JPEG XL: each call must return
// the encoder's error, which errors.Is matches to dataset.ErrNoEncoder.
func TestNServiceRequestsReportADatasetThatCannotBeEncoded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "N_SCP", Port: 0, BindAddress: "127.0.0.1",
	}, &network.BaseHandler{})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()
	server.SetSupportedAbstractSyntaxes([]string{network.ModalityPerformedProcedureStepUID})
	server.SetSupportedTransferSyntaxes([]string{network.JPEGXLJPEGRecompressionUID})

	scu := network.NewSCU(network.SCUConfig{CallingAE: "N_SCU", CalledAE: "N_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, []network.PresentationContextItem{{
		ID: 1, AbstractSyntax: network.ModalityPerformedProcedureStepUID,
		TransferSyntaxes: []string{network.JPEGXLJPEGRecompressionUID},
	}}); err != nil {
		t.Fatalf("associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	const class, instance = network.ModalityPerformedProcedureStepUID, "1.2.826.0.1.3680043.10.511.7.1"
	calls := map[string]func(*dataset.Dataset) error{
		"NEventReport": func(ds *dataset.Dataset) error {
			_, err := scu.NEventReport(ctx, class, instance, 1, ds)
			return err
		},
		"NSet": func(ds *dataset.Dataset) error {
			_, err := scu.NSet(ctx, class, instance, ds)
			return err
		},
		"NAction": func(ds *dataset.Dataset) error {
			_, err := scu.NAction(ctx, class, instance, 1, ds)
			return err
		},
		"NCreate": func(ds *dataset.Dataset) error {
			_, err := scu.NCreate(ctx, class, instance, ds)
			return err
		},
	}
	for _, name := range []string{"NEventReport", "NSet", "NAction", "NCreate"} {
		ds, _ := nativeGray(t)
		err := calls[name](ds)
		if !errors.Is(err, dataset.ErrNoEncoder) {
			t.Errorf("%s with a data set the syntax cannot carry returned %v, want ErrNoEncoder", name, err)
		}
	}
}
