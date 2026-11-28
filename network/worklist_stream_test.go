package network

import (
	"context"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// listing is a worklist streamer that sends the matches given, then fails with
// err when it is set, or waits for the C-CANCEL when wait is set.
type listing struct {
	matches []WorklistMatch
	err     error
	wait    bool
	stopped chan struct{}
}

func (l *listing) StreamWorklist(ctx context.Context, _ *dataset.Dataset, out chan<- WorklistMatch) error {
	for _, m := range l.matches {
		select {
		case out <- m:
		case <-ctx.Done():
			close(l.stopped)
			return ctx.Err()
		}
	}
	if l.wait {
		<-ctx.Done()
		close(l.stopped)
		return ctx.Err()
	}
	return l.err
}

func startWorklist(t *testing.T, ctx context.Context, streamer WorklistStreamer) *SCU {
	t.Helper()
	server, err := StartServer(ctx, SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{VerificationSOPClassUID, ModalityWorklistInformationModelFindUID}},
		&WorklistStreamHandler{Streamer: streamer})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	scu := NewSCU(SCUConfig{CallingAE: "MODALITY", CalledAE: "ARCHIVE", Address: server.Addr()})
	if err := scu.Associate(ctx, []PresentationContextItem{{
		ID: 1, AbstractSyntax: ModalityWorklistInformationModelFindUID,
		TransferSyntaxes: []string{ExplicitVRLittleEndianUID}}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = scu.Association().transport.Close() })
	return scu
}

// TestWorklistStreamHandlerChoosesItsStatuses: matches are sent as the streamer
// finds them, each with its pending status, FF00 or FF01; a streamer's
// StatusError is the final status with its Error Comment; and a plain error is
// C000.
func TestWorklistStreamHandlerChoosesItsStatuses(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	matches := []WorklistMatch{
		{DataSet: patientMatch(0, "ONE").DataSet}, {DataSet: patientMatch(0, "TWO").DataSet, Status: StatusPendingWarning},
		{DataSet: patientMatch(0, "THREE").DataSet, Status: 0x1234},
	}
	for _, c := range []struct {
		name    string
		err     error
		status  uint16
		comment string
	}{
		{"success", nil, StatusSuccess, ""},
		{"out of resources", NewStatusError(StatusOutOfResources, "limit reached"), StatusOutOfResources, "limit reached"},
		{"a plain error", errors.New("boom"), StatusUnableToProcess, ""},
	} {
		scu := startWorklist(t, ctx, &listing{matches: matches, err: c.err})
		var statuses []uint16
		result, err := scu.FindEach(ctx, ModalityWorklistInformationModelFindUID, dataset.NewDataset(), FindOptions{},
			func(m FindMatch) error { statuses = append(statuses, m.Status); return nil })
		if err != nil || result.Status != c.status || result.ErrorComment != c.comment {
			t.Errorf("%s: %+v, %v", c.name, result, err)
		}
		if len(statuses) != 3 || statuses[0] != StatusPending || statuses[1] != StatusPendingWarning || statuses[2] != StatusPending {
			t.Errorf("%s: pending statuses %x, want FF00 FF01 FF00", c.name, statuses)
		}
	}
}

// TestWorklistStreamHandlerStopsOnCancel: a C-CANCEL ends the streamer through
// its context, and the final status is Cancel.
func TestWorklistStreamHandlerStopsOnCancel(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	streamer := &listing{matches: []WorklistMatch{{DataSet: patientMatch(0, "ONE").DataSet}}, wait: true, stopped: make(chan struct{})}
	scu := startWorklist(t, ctx, streamer)
	boom := errors.New("enough")
	result, err := scu.FindEach(ctx, ModalityWorklistInformationModelFindUID, dataset.NewDataset(), FindOptions{},
		func(FindMatch) error { return boom })
	if !errors.Is(err, boom) || result == nil || result.Status != StatusQRCancelMatchingTerminated {
		t.Fatalf("%+v, %v", result, err)
	}
	<-streamer.stopped
}

// TestWorklistStreamHandlerWithoutAStreamer: a handler with none says so.
func TestWorklistStreamHandlerWithoutAStreamer(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	scu := startWorklist(t, ctx, nil)
	result, err := scu.FindEach(ctx, ModalityWorklistInformationModelFindUID, dataset.NewDataset(), FindOptions{},
		func(FindMatch) error { return nil })
	if err != nil || result.Status != StatusUnableToProcess {
		t.Errorf("%+v, %v", result, err)
	}
}
