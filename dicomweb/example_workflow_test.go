package dicomweb_test

import (
	"context"
	"net/http"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dicomweb"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/service"
)

// The workflow services over DICOMweb, beside the DIMSE SCP that serves the
// same stores: UPS-RS, Storage Commitment, and the Modality Scheduled and
// Performed Procedure Steps (PS3.18 11, 13 to 15).
func Example_workflowServices() {
	ups := &network.UPSService{Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions()}
	worklist := dicomweb.NewWorklist(ups, dicomweb.WorklistOptions{})
	ups.Notifier = worklist // or network.UPSNotifiers{worklist, scp} beside a DIMSE SCP

	var provider network.StorageCommitmentProvider // dcmstore.NewHandler(store), for one
	mpps := &service.MPPSService{Store: service.NewMPPSMemoryStore()}
	_ = &network.MPPSHandler{Service: mpps} // the handler an MPPS SCP serves, on the same steps
	scheduled := network.WorklistFunc(func(ctx context.Context, query *dataset.Dataset) ([]*dataset.Dataset, error) {
		return nil, nil // the matches of a Modality Worklist C-FIND
	})

	server := dicomweb.NewServer(nil, // no archive: these services alone
		dicomweb.WithWorklist(worklist),
		dicomweb.WithCommitments(dicomweb.NewCommitments(provider, dicomweb.CommitmentOptions{})),
		dicomweb.WithScheduledProcedureSteps(scheduled, 0),
		dicomweb.WithPerformedProcedureStepService(mpps))
	_ = http.Handler(server) // behind authentication, under /dicom-web
}
