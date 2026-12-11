package cli

import (
	"context"
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// TestQrscpViewFlagsSetTheStoreLimits: -view-instances bounds the headers a
// request in the Enhanced view may read. With three CT slices stored, a
// C-FIND naming no patient is answered under the default and refused Out of
// Resources (A700) under -view-instances 2; -view-cache-bytes is offered too.
func TestQrscpViewFlagsSetTheStoreLimits(t *testing.T) {
	find := func(args ...string) error {
		t.Helper()
		var c QRSCPCommand
		fs := flag.NewFlagSet("qrscp", flag.ContinueOnError)
		c.AddFlags(fs)
		if err := fs.Parse(append([]string{"-output", t.TempDir()}, args...)); err != nil {
			t.Fatal(err)
		}
		store, err := c.openStore()
		if err != nil {
			t.Fatal(err)
		}
		for _, ds := range testseries.Build(t, testseries.Spec{Modality: "CT", Rows: 8, Columns: 8, Slices: 3,
			PixelSpacing: 0.5, Gap: 2}) {
			if _, err := store.Store(context.Background(), ds); err != nil {
				t.Fatal(err)
			}
		}
		identifier := dataset.NewDataset()
		testseries.Set(t, identifier, tag.New(0x0008, 0x0052), dataelem.CS, "SERIES")
		testseries.Set(t, identifier, tag.New(0x0008, 0x0053), dataelem.CS, "ENHANCED")
		testseries.Set(t, identifier, tag.New(0x0020, 0x000E), dataelem.UI, "")
		_, err = dcmstore.NewHandler(store).HandleCFind(context.Background(), &network.CFindRequest{
			AffectedSOPClass:    network.StudyRootQueryRetrieveFind,
			DataSet:             identifier,
			ExtendedNegotiation: network.QueryExtendedNegotiation{EnhancedConversion: true}.Encode(),
		})
		return err
	}
	if err := find(); err != nil {
		t.Errorf("a C-FIND in the view under the default limits: %v", err)
	}
	var refused *network.StatusError
	if err := find("-view-instances", "2"); !errors.As(err, &refused) || refused.Status != network.StatusQRRefusedOutOfResourcesFind {
		t.Errorf("a C-FIND in the view under -view-instances 2: %v, want A700", err)
	}

	var c QRSCPCommand
	fs := flag.NewFlagSet("qrscp", flag.ContinueOnError)
	c.AddFlags(fs)
	var help strings.Builder
	fs.SetOutput(&help)
	fs.PrintDefaults()
	for _, want := range []string{"-view-instances", "-view-cache-bytes", "0: 2000", "0: 268435456"} {
		if !strings.Contains(help.String(), want) {
			t.Errorf("qrscp's flags do not show %q", want)
		}
	}
}
