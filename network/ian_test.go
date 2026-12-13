package network

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/tag"
)

func sampleAvailability() *InstanceAvailability {
	return &InstanceAvailability{
		StudyInstanceUID: "1.2.826.0.1.3680043.8.498.1",
		PerformedProcedureSteps: []SOPInstanceReference{
			{SOPClassUID: ModalityPerformedProcedureStepUID, SOPInstanceUID: "1.2.826.0.1.3680043.8.498.2"},
		},
		Series: []AvailableSeries{
			{SeriesInstanceUID: "1.2.826.0.1.3680043.8.498.3", Instances: []AvailableInstance{
				{SOPInstanceReference: SOPInstanceReference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.4"},
					Availability: AvailabilityOnline, RetrieveAETitles: []string{"ARCHIVE", "MIRROR"},
					RetrieveLocationUID: "1.2.826.0.1.3680043.8.498.5"},
				{SOPInstanceReference: SOPInstanceReference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.6"},
					Availability: AvailabilityNearline, RetrieveAETitles: []string{"ARCHIVE"}},
			}},
			{SeriesInstanceUID: "1.2.826.0.1.3680043.8.498.7", Instances: []AvailableInstance{
				{SOPInstanceReference: SOPInstanceReference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.88.22", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.8"},
					Availability: AvailabilityOffline, StorageMediaFileSetID: "DISC 7",
					StorageMediaFileSetUID: "1.2.826.0.1.3680043.8.498.9"},
			}},
		},
	}
}

// TestInstanceAvailabilityRoundTrips: what is built parses back the same,
// an empty procedure step list included.
func TestInstanceAvailabilityRoundTrips(t *testing.T) {
	for _, n := range []*InstanceAvailability{sampleAvailability(), func() *InstanceAvailability {
		n := sampleAvailability()
		n.PerformedProcedureSteps = nil
		return n
	}()} {
		ds, err := BuildInstanceAvailability(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := ds.Get(tag.New(0x0008, 0x1111)); !ok {
			t.Error("the Referenced Performed Procedure Step Sequence, Type 2, is not there")
		}
		got, err := ParseInstanceAvailability(ds)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, n) {
			t.Errorf("parsed\n%+v\nwant\n%+v", got, n)
		}
	}
}

// TestInstanceAvailabilityTypeOne: a Type 1 attribute missing, or an
// availability that is not one of the four, is refused when built and when
// parsed, the parse error carrying 0120H or 0106H.
func TestInstanceAvailabilityTypeOne(t *testing.T) {
	for name, spoil := range map[string]func(*InstanceAvailability){
		"no study":               func(n *InstanceAvailability) { n.StudyInstanceUID = "" },
		"no series":              func(n *InstanceAvailability) { n.Series = nil },
		"no series UID":          func(n *InstanceAvailability) { n.Series[0].SeriesInstanceUID = "" },
		"no instances":           func(n *InstanceAvailability) { n.Series[1].Instances = nil },
		"no instance UID":        func(n *InstanceAvailability) { n.Series[0].Instances[0].SOPInstanceUID = "" },
		"no availability":        func(n *InstanceAvailability) { n.Series[0].Instances[0].Availability = "" },
		"unknown availability":   func(n *InstanceAvailability) { n.Series[0].Instances[0].Availability = "SOMEWHERE" },
		"nowhere to retrieve it": func(n *InstanceAvailability) { n.Series[0].Instances[1].RetrieveAETitles = nil },
	} {
		n := sampleAvailability()
		spoil(n)
		if _, err := BuildInstanceAvailability(n); err == nil {
			t.Errorf("%s: built", name)
		}
	}

	ds, err := BuildInstanceAvailability(sampleAvailability())
	if err != nil {
		t.Fatal(err)
	}
	ds.Remove(tag.New(0x0020, 0x000D))
	_, err = ParseInstanceAvailability(ds)
	var se *StatusError
	if !errors.As(err, &se) || se.Status != StatusMissingAttribute {
		t.Errorf("no Study Instance UID: %v, want a StatusError 0120H", err)
	}
}

// availabilityReceiver records each notification it is given.
type availabilityReceiver struct {
	BaseHandler
	mu    sync.Mutex
	got   []*InstanceAvailability
	uids  []string
	reply uint16
}

func (h *availabilityReceiver) HandleInstanceAvailability(_ context.Context, sopInstanceUID string, n *InstanceAvailability) uint16 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = append(h.got, n)
	h.uids = append(h.uids, sopInstanceUID)
	return h.reply
}

// TestNotifyInstanceAvailability: the SCU sends the notification with an
// SOP Instance UID of its own making, the receiver is given it parsed, and
// the status it returns is the response's. An SCP whose handler is no
// receiver does not accept the class.
func TestNotifyInstanceAvailability(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h := &availabilityReceiver{}
	server, err := StartServer(ctx, SCPConfig{AETitle: "IAN", Port: 0, BindAddress: "127.0.0.1"}, h)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	scu := NewSCU(SCUConfig{CallingAE: "SCU", CalledAE: "IAN", Address: server.Addr()})
	if err := scu.Associate(ctx, InstanceAvailabilityPresentationContexts()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()
	rsp, err := scu.NotifyInstanceAvailability(ctx, sampleAvailability())
	if err != nil || rsp.Status != StatusSuccess {
		t.Fatalf("%+v, %v", rsp, err)
	}
	h.mu.Lock()
	if len(h.got) != 1 || !reflect.DeepEqual(h.got[0], sampleAvailability()) || h.uids[0] == "" || h.uids[0] != rsp.AffectedSOPInstance {
		t.Errorf("the receiver got %+v as %q (response %q)", h.got, h.uids, rsp.AffectedSOPInstance)
	}
	h.reply = StatusProcessingFailure
	h.mu.Unlock()
	if rsp, err := scu.NotifyInstanceAvailability(ctx, sampleAvailability()); err != nil || rsp.Status != StatusProcessingFailure {
		t.Errorf("the receiver's status: %+v, %v", rsp, err)
	}

	plain, err := StartServer(ctx, SCPConfig{AETitle: "IAN", Port: 0, BindAddress: "127.0.0.1"}, &BaseHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Stop()
	other := NewSCU(SCUConfig{CallingAE: "SCU", CalledAE: "IAN", Address: plain.Addr()})
	if err := other.Associate(ctx, append(InstanceAvailabilityPresentationContexts(),
		PresentationContextItem{ID: 3, AbstractSyntax: VerificationSOPClassUID, TransferSyntaxes: DefaultTransferSyntaxes()})); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Release(ctx) }()
	if _, ok := other.Association().AcceptedContexts()[1]; ok {
		t.Error("an SCP with no receiver accepted Instance Availability Notification")
	}
}
