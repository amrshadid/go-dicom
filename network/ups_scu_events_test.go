package network

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
)

// eventReportingPeer accepts one association, answers each N-ACTION with
// success, and after the first sends the N-EVENT-REPORTs it is given on the
// UPS Event context, then a C-ECHO-RQ the subscriber has no reason to take.
// The status of each answer it reads goes to answers.
func eventReportingPeer(t *testing.T, ctx context.Context, conn net.Conn, events []uint16, answers chan<- uint16) {
	transport := NewTransport(conn, DefaultMaxPDUSize)
	defer transport.Close()
	pdu, err := transport.ReadPDU(ctx)
	if err != nil {
		t.Errorf("peer: read RQ: %v", err)
		return
	}
	rq := pdu.(*AssociateRQ)
	assoc := NewAssociation(transport)
	as := map[string]bool{UnifiedProcedureStepWatchUID: true, UnifiedProcedureStepEventUID: true}
	ts := map[string]bool{ExplicitVRLittleEndianUID: true, ImplicitVRLittleEndianUID: true}
	if err := assoc.AcceptAssociation(ctx, rq, as, ts, DefaultMaxPDUSize); err != nil {
		t.Errorf("peer: accept: %v", err)
		return
	}
	eventPC, _ := FindPresentationContextID(assoc.AcceptedContexts(), UnifiedProcedureStepEventUID)

	sent := false
	var messageID uint16 = 100
	for {
		pcID, cmdData, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			return
		}
		if !isCmd {
			continue
		}
		cmdDS, err := DecodeCommandDataset(cmdData)
		if err != nil {
			t.Errorf("peer: decode: %v", err)
			return
		}
		field, msgID, status, _ := ParseCommandDataset(cmdDS)
		if HasDataSet(cmdDS) {
			if _, _, _, err := assoc.ReceivePData(ctx); err != nil {
				return
			}
		}
		switch field {
		case CommandNActionRQ:
			actionType, _ := getUSValue(cmdDS, tagActionTypeID)
			requested, _ := GetRequestedSOPInstanceUID(cmdDS)
			rsp, _ := EncodeCommandDataset(BuildNActionRSP(msgID, UnifiedProcedureStepWatchUID, requested, actionType, StatusSuccess))
			if err := assoc.SendPData(ctx, pcID, rsp, true); err != nil {
				return
			}
			if sent {
				continue
			}
			sent = true
			for _, eventType := range events {
				messageID++
				cmd, _ := EncodeCommandDataset(BuildNEventReportRQ(messageID, UnifiedProcedureStepEventUID,
					"1.2.3.4", eventType, true))
				attrs := dataset.NewDataset()
				_ = attrs.Add(dataelem.NewDataElement(tagProcedureStepState, dataelem.CS, []byte("COMPLETED ")))
				data, _ := EncodeDataset(attrs, assoc.TransferSyntaxFor(eventPC))
				if assoc.SendPData(ctx, eventPC, cmd, true) != nil || assoc.SendPData(ctx, eventPC, data, false) != nil {
					return
				}
			}
			messageID++
			echo, _ := EncodeCommandDataset(BuildCEchoRQ(messageID))
			if assoc.SendPData(ctx, eventPC, echo, true) != nil {
				return
			}
		case CommandNEventReportRSP, CommandCEchoRSP:
			answers <- status
		default:
			t.Errorf("peer: unexpected command 0x%04X", field)
			return
		}
	}
}

// TestUPSEventsOnTheSubscriptionAssociation: an SCP may report a
// subscription's events on the association it came on. ServeUPSEvents hands
// each to OnUPSEvent and answers with the status it returns, refuses a
// request that is no event report, and stops when its context ends with the
// association still usable for the unsubscribe after.
func TestUPSEventsOnTheSubscriptionAssociation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// TCP rather than net.Pipe: the peer sends its reports without waiting
	// for the answers, which an unbuffered pipe would deadlock.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	answers := make(chan uint16, 8)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		eventReportingPeer(t, ctx, conn, []uint16{UPSEventStateReport, UPSEventCancelRequested}, answers)
	}()

	received := make(chan *UPSEvent, 8)
	scu := NewSCU(SCUConfig{
		CallingAE: "WATCHER", CalledAE: "UPS_SCP",
		Address: listener.Addr().String(),
		OnUPSEvent: func(_ context.Context, event *UPSEvent) uint16 {
			received <- event
			if event.EventTypeID == UPSEventCancelRequested {
				return StatusProcessingFailure
			}
			return StatusSuccess
		},
	})
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: UnifiedProcedureStepWatchUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: UnifiedProcedureStepEventUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatalf("associate: %v", err)
	}
	if rsp, err := scu.SubscribeUPS(ctx, "", false); err != nil || rsp.Status != StatusSuccess {
		t.Fatalf("subscribe: %v, %+v", err, rsp)
	}

	serveCtx, stop := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() { served <- scu.ServeUPSEvents(serveCtx) }()

	for i, want := range []uint16{UPSEventStateReport, UPSEventCancelRequested} {
		select {
		case event := <-received:
			if event.EventTypeID != want || event.SOPInstanceUID != "1.2.3.4" {
				t.Errorf("event %d: type %d on %q, want %d on 1.2.3.4", i, event.EventTypeID, event.SOPInstanceUID, want)
			}
			if state := servicecore.TextValue(event.Attributes, tagProcedureStepState); state != "COMPLETED" {
				t.Errorf("event %d reports state %q, want COMPLETED", i, state)
			}
		case <-ctx.Done():
			t.Fatalf("event %d never reached OnUPSEvent", i)
		}
	}
	for i, want := range []uint16{StatusSuccess, StatusProcessingFailure, StatusRefusedSOPClassNotSupported} {
		select {
		case got := <-answers:
			if got != want {
				t.Errorf("answer %d: status 0x%04X, want 0x%04X", i, got, want)
			}
		case <-ctx.Done():
			t.Fatalf("answer %d never reached the peer", i)
		}
	}

	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("ServeUPSEvents ended with %v, want nil once its context ended", err)
		}
	case <-ctx.Done():
		t.Fatal("ServeUPSEvents did not stop when its context ended")
	}
	if rsp, err := scu.UnsubscribeUPS(ctx, ""); err != nil || rsp.Status != StatusSuccess {
		t.Errorf("unsubscribe after ServeUPSEvents stopped: %v, %+v; the association should still serve", err, rsp)
	}
	_ = scu.Abort(ctx)
}
