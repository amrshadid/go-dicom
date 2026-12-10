package dicomweb

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// TestWorklistAgainstDcm4cheeArc is the acceptance run of the Worklist
// client against a UPS-RS origin server that is not ours: dcm4chee-arc, at
// the service URL GODICOM_DCM4CHEE_UPSRS names (its WORKLIST AE, as
// http://host:8080/dcm4chee-arc/aets/WORKLIST/rs). It walks one Workitem
// through Create (PS3.18 11.4), Retrieve (11.5), Search (11.9) and
// Subscribe (11.10), opens the notification connection at the URL the
// Subscribe gives (Content-Location, Table 11.10.3-2; dcm4chee-arc serves
// it under .../ws/, not the service's /subscribers/{aet}), claims the
// Workitem (11.7) and reads the IN PROGRESS UPS State Report it raises
// (PS3.4 CC.2.4.3), cancels it, and unsubscribes (11.11).
// scripts/tools/dcm4chee-arc.sh starts the archive and prints the variable; the
// interop CI job runs this test and counts a skip as a failure.
func TestWorklistAgainstDcm4cheeArc(t *testing.T) {
	base := os.Getenv("GODICOM_DCM4CHEE_UPSRS")
	if base == "" {
		t.Skip("GODICOM_DCM4CHEE_UPSRS names no dcm4chee-arc UPS-RS service")
	}
	c, err := NewClient(base)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	label := "go-dicom acceptance " + uid.Generate()
	workitem := newWorkitem(label)
	// What dcm4chee-arc requires of a Create beyond our minimum: the start
	// date and time and the priority (both Type 1 in PS3.4 Table CC.2.5-3).
	_ = workitem.Add(dataelem.NewDataElement(tag.New(0x0040, 0x4005), dataelem.DT, time.Now().UTC().Format("20060102150405")))
	_ = workitem.Add(dataelem.NewDataElement(tag.New(0x0074, 0x1200), dataelem.CS, "MEDIUM"))
	asked := uid.Generate()
	created, err := c.CreateWorkitem(ctx, asked, workitem)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// dcm4chee-arc 5.36.0 does not keep the UID the ?{workitem} query
	// gives (11.4.1.1) and assigns its own, which Location names.
	step := path.Base(created.Location)
	if !validUID(step) || !strings.Contains(created.Location, "/workitems/") {
		t.Fatalf("Create Location %q names no Workitem", created.Location)
	}
	if step != asked {
		t.Logf("dcm4chee-arc created %s, not the %s asked for", step, asked)
	}

	got, err := c.RetrieveWorkitem(ctx, step)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if state, _ := got.GetTextValue(tagProcedureStepState); strings.TrimSpace(state) != "SCHEDULED" {
		t.Fatalf("Retrieve: Procedure Step State %q, want SCHEDULED", state)
	}
	found, err := c.SearchForWorkitems(ctx, Query{Match: map[string]string{"ProcedureStepLabel": label}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("Search by label found %d Workitems, want 1", len(found))
	}

	const aet = "GODICOMWATCH"
	subscribed, err := c.SubscribeToWorkitems(ctx, step, aet, WorkitemSubscription{})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	channel, err := c.OpenEventChannelAt(ctx, subscribed.ContentLocation)
	if err != nil {
		t.Fatalf("open the notification connection at %q: %v", subscribed.ContentLocation, err)
	}
	defer func() { _ = channel.Close() }()

	transaction := uid.Generate()
	if _, err := c.ChangeWorkitemState(ctx, step, aet, transaction, network.UPSInProgress); err != nil {
		t.Fatalf("claim: %v", err)
	}
	for {
		event, err := channel.Next(ctx)
		if err != nil {
			t.Fatalf("no IN PROGRESS UPS State Report: %v", err)
		}
		if event.SOPInstanceUID != step || event.EventTypeID != network.UPSEventStateReport {
			continue
		}
		state, _ := event.Attributes.GetTextValue(tagProcedureStepState)
		if strings.TrimSpace(state) == string(network.UPSInProgress) {
			break
		}
	}

	if _, err := c.ChangeWorkitemState(ctx, step, aet, transaction, network.UPSCanceled); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := c.UnsubscribeFromWorkitems(ctx, step, aet); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
}
